package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

type fakeWaiter struct {
	l      *testkit.Loader
	err    error
	ready  func() bool
	closed bool
}

func (w *fakeWaiter) Wait(ctx context.Context) (mainloader.Loader, error) {
	if !w.ready() {
		return nil, errors.New("normal device still open")
	}

	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("no deadline")
	}

	return w.l, w.err
}

func (w *fakeWaiter) Close() error {
	w.closed = true
	return nil
}

func TestUpdateMain(t *testing.T) {
	const retry = "restarts by itself within two minutes"

	for _, tc := range []struct {
		name, failure string
		mode          bool // update mode requested
		activated     bool
	}{
		{"dry run", "", false, false},
		{"no access", "cannot be reached", false, false},
		{"receiver", "the USB receiver is connected", false, false},
		{"cancel", "cancelled", false, false},
		{"rejected", retry, true, false},
		{"no loader", retry, true, false},
		{"unplugged", retry, true, false},
		{"bad flash", retry, true, false},
		{"bad flag", "state of the device is unknown", true, true},
		{"success", "", true, true},
		{"same version", "", true, true},
		{"reset error", "", true, true},
		{"wrong board", "the board is not the same", true, true},
		{"radio changed", "did not come back", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				img, err := firmware.Parse(testkit.MainImage(2000))
				if err != nil {
					t.Fatal(err)
				}

				kind := firmware.RF
				if tc.name == "receiver" {
					kind = firmware.Dongle
				}

				s, c, p := currentSession(kind)
				_, c2, p2 := currentSession(kind)
				c.Replies = append(c.Replies, c2.Replies...)
				p.Replies = append(p.Replies, p2.Replies...)

				if tc.name == "rejected" {
					c.Replies = append(c.Replies, testkit.Reply(0x1f, 1))
				} else {
					c.Replies = append(c.Replies, testkit.Reply(0x1f))
				}

				closed := false
				s.Close = func() { closed = true }

				l := new(testkit.Loader)
				w := &fakeWaiter{l: l, ready: func() bool { return closed }}

				switch tc.name {
				case "no loader":
					w.err = errors.New("absent")
				case "unplugged":
					l.FailAt = 10
				case "bad flash":
					l.Corrupt = 1990
				case "bad flag":
					l.BadFlag = true
				case "reset error":
					l.ResetErr = errors.New("disconnected")
				}

				var log bytes.Buffer

				u := updater{
					link: device.Link{
						Discover: func() (device.Attachment, error) { return s.Attachment, nil },
						Open: func(device.Attachment) (*device.Session, error) {
							if !closed {
								return s, nil
							}

							next, cfg, ota := currentSession(kind)
							next.Close = func() {}

							switch tc.name {
							case "wrong board":
								cfg.Replies[2] = testkit.Reply(4, 0x14, 0x20, 98)
							case "radio changed":
								ota.Replies[0][8]++
							case "success":
								h := cfg.Replies[1][1:]
								h[16] = 0x29
								h[31] = testkit.Checksum(h[2:31])
							}

							return next, nil
						},
						Idle:  func() error { return nil },
						Probe: device.Probe,
					},
					out: &log,
					prepareLoader: func(device.Attachment) (mainloader.Waiter, error) {
						if tc.name == "no access" {
							return nil, errors.New("denied")
						}

						return w, nil
					},
					confirm: func(*firmware.Image) error {
						if tc.name == "cancel" {
							return errors.New("cancelled")
						}

						return nil
					},
				}

				err = u.run(t.Context(), img, tc.name != "dry run")
				if (tc.failure == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("error %v, log %s", err, log.String())
				}

				if tc.name == "receiver" {
					// Only the identity was asked for.
					if len(c.Writes) != 2 || len(p.Writes) != 1 || len(l.Writes) != 0 {
						t.Fatal("receiver was switched or written")
					}

					return
				}

				request := testkit.ConfigRequest(0x1f, 3, 0, 0x22)
				if bytes.Equal(c.Writes[len(c.Writes)-1], request) != tc.mode {
					t.Fatalf("last command %x", c.Writes[len(c.Writes)-1])
				}

				if (l.Meta != nil) != tc.activated || l.Resets != 0 && !tc.activated || tc.name == "bad flag" && l.Resets != 0 {
					t.Fatalf("activation %x, %d resets", l.Meta, l.Resets)
				}

				if tc.failure == "" && tc.activated && (l.Resets != 1 || !bytes.Equal(l.Slot, img.Data)) {
					t.Fatal("incomplete update")
				}

				opened := len(l.Writes) > 0
				if !closed || opened && !l.Closed || w.closed == (tc.name == "no access") {
					t.Fatal("device left open")
				}

				if strings.Contains(log.String(), "did not change") != (tc.name == "same version" || tc.name == "reset error") {
					t.Fatal(log.String())
				}
			})
		})
	}
}

func TestUpdateLegacyMainWithoutModeAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := firmware.Parse(testkit.MainImage(2000))
		if err != nil {
			t.Fatal(err)
		}

		s, c, p := sessionWith(firmware.RF, 0x7154, 0x1048, 1)
		s.Location = "USB(1)"
		a := s.Attachment
		_, c2, p2 := sessionWith(firmware.RF, 0x7154, 0x1048, 1)
		c.Replies = append(c.Replies, c2.Replies...)
		p.Replies = append(p.Replies, p2.Replies...)
		// Deliberately no 0x1F reply: 7.1.5.4 switches without an ACK.

		closed := false
		s.Close = func() { closed = true }

		l := new(testkit.Loader)
		w := &fakeWaiter{l: l, ready: func() bool { return closed }}

		var log bytes.Buffer

		u := updater{
			link: device.Link{
				Discover: func() (device.Attachment, error) { return a, nil },
				Open: func(device.Attachment) (*device.Session, error) {
					if !closed {
						return s, nil
					}

					next, _, _ := sessionWith(firmware.RF, 0x7228, 0x1048, 0)
					next.Attachment = a
					next.Close = func() {}

					return next, nil
				},
				Idle:  func() error { return nil },
				Probe: device.Probe,
			},
			out:           &log,
			prepareLoader: func(device.Attachment) (mainloader.Waiter, error) { return w, nil },
			confirm:       func(*firmware.Image) error { return nil },
		}

		if err := u.run(t.Context(), img, true); err != nil {
			t.Fatalf("%v\n%s", err, &log)
		}

		if !closed || !l.Closed || l.Resets != 1 || !bytes.Equal(l.Slot, img.Data) {
			t.Fatal("legacy no-ACK update did not complete through the loader")
		}

		if !strings.Contains(log.String(), "did not confirm") {
			t.Fatalf("missing no-ACK note in log: %s", &log)
		}
	})
}

// Factory 7.1.5.4 Main can leave normal mode without acknowledging 0x1F.
// The loader must still appear on the original port; a received rejection
// and a modern firmware that stays silent remain terminal.
func TestLegacyMainModeSwitchWithoutAck(t *testing.T) {
	img, err := firmware.Parse(testkit.MainImage(2000))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		legacy  bool
		replies [][]byte
		ok      bool
		opened  bool
		mention string
	}{
		{"legacy no ack", true, nil, true, true, "did not confirm"},
		{"legacy rejected", true, [][]byte{testkit.Reply(0x1f, 1)}, false, false, "rejected"},
		{"legacy bad response", true, [][]byte{{0x5a, 0xa5, 0x1f, 1, 0}}, false, false, "invalid response"},
		{"modern no ack", false, nil, false, false, "context deadline exceeded"},
		{"modern ack", false, [][]byte{testkit.Reply(0x1f)}, true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := &testkit.Port{Replies: tc.replies}
				closed := false
				s := &device.Session{Config: cfg, Close: func() { closed = true }}
				l := new(testkit.Loader)
				w := &fakeWaiter{l: l, ready: func() bool { return closed }}

				var log bytes.Buffer

				u := updater{out: &log}

				err := u.programMain(t.Context(), s, w, img, tc.legacy)
				if (tc.ok && err != nil) || (!tc.ok && (err == nil || !strings.Contains(err.Error(), tc.mention))) {
					t.Fatalf("%v, log %s", err, log.String())
				}

				if !tc.ok && closed {
					t.Fatal("normal device closed after terminal failure")
				}

				if tc.ok {
					if !closed || !l.Closed || !bytes.Equal(l.Slot, img.Data) {
						t.Fatalf("closed=%t loader=%t", closed, l.Closed)
					}
				} else if l.Meta != nil || len(l.Writes) != 0 {
					t.Fatal("wrote to loader after failed mode switch")
				}

				if tc.mention != "" && !strings.Contains(log.String()+fmt.Sprint(err), tc.mention) {
					t.Fatalf("missing %q in %q, %v", tc.mention, log.String(), err)
				}
			})
		})
	}
}
