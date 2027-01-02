package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestDump(t *testing.T) {
	for _, tc := range []struct{ name, failure string }{
		{"success", ""},
		{"receiver", "needs the controller"},
		{"exists", "exists"},
		{"rejected", "Main mode"},
		{"no loader", "Main loader"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				kind := firmware.RF
				if tc.name == "receiver" {
					kind = firmware.Dongle
				}

				s, c, _ := currentSession(kind)
				if tc.name == "rejected" {
					c.Replies = append(c.Replies, testkit.Reply(0x1f, 1))
				} else {
					c.Replies = append(c.Replies, testkit.Reply(0x1f))
				}

				closed := false
				s.Close = func() { closed = true }

				f := testkit.NewFlash()
				w := &fakeDumpWaiter{l: f, ready: func() bool { return closed }}

				if tc.name == "no loader" {
					w.err = errors.New("absent")
				}

				path := filepath.Join(t.TempDir(), "boot.bin")
				if tc.name == "exists" {
					if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
						t.Fatal(err)
					}
				}

				var log bytes.Buffer

				u := updater{
					link: device.Link{
						Discover: func() (device.Attachment, error) { return s.Attachment, nil },
						Open:     func(device.Attachment) (*device.Session, error) { return s, nil },
						Idle:     func() error { return nil },
						Probe:    device.Probe,
					},
					out:           &log,
					prepareLoader: func(device.Attachment) (mainloader.Waiter, error) { return w, nil },
				}

				err := u.dump(t.Context(), DumpOptions{Path: path, Start: 0x08000000, Size: 0x5000})
				if tc.failure != "" {
					if err == nil || !strings.Contains(err.Error(), tc.failure) {
						t.Fatalf("%v\n%s", err, &log)
					}

					got, _ := os.ReadFile(path)
					if want := map[bool]string{true: "keep"}[tc.name == "exists"]; string(got) != want {
						t.Errorf("left %q", got)
					}

					return
				}

				got, rerr := os.ReadFile(path)
				if err != nil || rerr != nil || !bytes.Equal(got, f.Mem[:0x5000]) {
					t.Fatalf("%d bytes, %v, %v\n%s", len(got), err, rerr, &log)
				}

				if f.Resets != 1 || strings.Contains(log.String(), "Restart request") {
					t.Errorf("%d resets, log: %s", f.Resets, &log)
				}

				if !strings.Contains(log.String(), "nothing was written") || !strings.Contains(log.String(), "SHA-256") {
					t.Errorf("log: %s", &log)
				}
			})
		})
	}
}

func TestDumpLegacyWithoutAck(t *testing.T) {
	for _, tc := range []struct {
		name    string
		main    uint16
		version uint16
		mode    byte
		ok      bool
		mention string
	}{
		{"legacy firmware", 0x7154, 0x1026, 1, true, "did not confirm"},
		{"modern firmware", 0x7228, 0x1048, 0, false, "context deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, c, _ := sessionWith(firmware.RF, tc.main, tc.version, tc.mode)
				closed := false
				s.Close = func() { closed = true }

				f := testkit.NewFlash()
				w := &fakeDumpWaiter{l: f, ready: func() bool { return closed }}

				path := filepath.Join(t.TempDir(), "boot.bin")

				var log bytes.Buffer

				u := updater{
					link: device.Link{
						Discover: func() (device.Attachment, error) { return s.Attachment, nil },
						Open:     func(device.Attachment) (*device.Session, error) { return s, nil },
						Idle:     func() error { return nil },
						Probe:    device.Probe,
					},
					out:           &log,
					prepareLoader: func(device.Attachment) (mainloader.Waiter, error) { return w, nil },
				}

				err := u.dump(t.Context(), DumpOptions{Path: path, Start: 0x08000000, Size: 0x5000})
				if (tc.ok && err != nil) || (!tc.ok && (err == nil || !strings.Contains(err.Error(), tc.mention))) {
					t.Fatalf("%v\n%s", err, &log)
				}

				if tc.ok {
					got, rerr := os.ReadFile(path)
					if rerr != nil || !bytes.Equal(got, f.Mem[:0x5000]) {
						t.Fatalf("%d bytes, %v", len(got), rerr)
					}

					if !closed || !w.closed || f.Resets != 1 {
						t.Fatal("legacy dump did not complete through the loader")
					}
				} else if len(c.Writes) != 3 || len(w.l.(*testkit.Flash).Sets) != 0 {
					t.Fatalf("modern no-ack dump reached loader: writes=%d", len(c.Writes))
				}

				if tc.mention != "" && !strings.Contains(log.String()+fmt.Sprint(err), tc.mention) {
					t.Fatalf("missing %q in %q, %v", tc.mention, log.String(), err)
				}
			})
		})
	}
}

type fakeDumpWaiter struct {
	l      mainloader.Loader
	err    error
	ready  func() bool
	closed bool
}

func (w *fakeDumpWaiter) Wait(context.Context) (mainloader.Loader, error) {
	if !w.ready() {
		return nil, errors.New("normal device still open")
	}

	return w.l, w.err
}

func (w *fakeDumpWaiter) Close() error {
	w.closed = true
	return nil
}
