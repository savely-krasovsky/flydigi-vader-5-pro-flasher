package update

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

var le = binary.LittleEndian

func TestMainTransition(t *testing.T) {
	img, err := firmware.Parse(testkit.MainImage(2000))
	if err != nil {
		t.Fatal(err)
	}

	a := device.Attachment{Kind: firmware.RF}

	id := device.Identity{Main: 0x7154, Version: 0x1026}
	if err := checkTransition(a, id, img); err == nil || !strings.Contains(err.Error(), "update rf") {
		t.Fatalf("legacy Main with old RF accepted: %v", err)
	}

	id.Version = 0x1048
	if err := checkTransition(a, id, img); err != nil {
		t.Fatal(err)
	}

	img.Legacy = true

	id.Version = 0x1026
	if err := checkTransition(a, id, img); err != nil {
		t.Fatalf("legacy Main image blocked: %v", err)
	}

	img.Legacy = false
	if err := checkTransition(device.Attachment{Kind: firmware.Dongle}, id, img); err != nil {
		t.Fatalf("receiver checked as wired Main update: %v", err)
	}
}

func TestUpdate(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		kind                  firmware.Target
		failure               string
		confirmations, probes int
		transfer              bool
	}{
		{"dry run", firmware.RF, "", 0, 1, false},
		{"same CRC", firmware.Dongle, "", 0, 1, false},
		{"app running", firmware.Dongle, "busy", 0, 1, false},
		{"cancel", firmware.RF, "cancelled", 1, 1, false},
		{"unplugged", firmware.RF, "reconnected during", 1, 1, false},
		{"swapped board", firmware.Dongle, "after the confirmation", 1, 2, false},
		{"wired", firmware.RF, "", 1, 2, true},
		{"receiver", firmware.Dongle, "", 1, 2, true},
		{"wrong port", firmware.RF, "another device came back", 1, 2, true},
		{"wrong board", firmware.Dongle, "the board is not the same", 1, 2, true},
		{"old image", firmware.RF, "did not come back", 1, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				img, err := firmware.Parse(testkit.TelinkImage(string(tc.kind), 516))
				if err != nil {
					t.Fatal(err)
				}

				stream := device.Reports(img.Data)
				s, c, p := currentSession(tc.kind)
				s.Location = "USB(1)"
				a := s.Attachment

				_, c2, p2 := currentSession(tc.kind)
				switch tc.name {
				case "same CRC":
					le.PutUint32(p.Replies[0][8:], img.CRC)
				case "swapped board":
					c2.Replies[2] = testkit.Reply(4, 0x14, 0x20, 99)
				}

				c.Replies = append(c.Replies, c2.Replies...)
				c.Replies = append(c.Replies, testkit.Reply(0x1f, 0))
				p.Replies = append(p.Replies, p2.Replies...)
				p.Replies = append(p.Replies, testkit.Echo(stream, false).Replies...)
				closed := false
				s.Close = func() {
					closed = true

					if tc.name == "wrong port" {
						a.Location = "USB(2)"
					}
				}

				var log bytes.Buffer

				confirmations := 0
				u := updater{
					link: device.Link{
						Discover: func() (device.Attachment, error) { return a, nil },
						Open: func(device.Attachment) (*device.Session, error) {
							if !closed {
								return s, nil
							}

							next, cfg, ota := currentSession(tc.kind)
							next.Attachment = a
							next.Close = func() {}

							if tc.name == "wrong board" {
								cfg.Replies[2] = testkit.Reply(4, 0x14, 0x20, 98)
							}

							if tc.name != "old image" {
								le.PutUint32(ota.Replies[0][8:], img.CRC)
							}

							return next, nil
						},
						Idle: func() error {
							if tc.name == "app running" {
								return errors.New("busy")
							}

							return nil
						},
						Probe: device.Probe,
					},
					out: &log,
					confirm: func(*firmware.Image) error {
						confirmations++

						if tc.name == "cancel" {
							return errors.New("cancelled")
						}

						if tc.name == "unplugged" {
							a.OTAPath = "different"
						}

						return nil
					},
				}

				err = u.run(t.Context(), img, tc.name != "dry run")
				if (tc.failure == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("error %v, log %s", err, log.String())
				}

				cfgCount, otaCount := 2*tc.probes, tc.probes
				if tc.transfer {
					otaCount += len(stream)

					if tc.kind == firmware.RF {
						cfgCount++
					}
				}

				if !closed || confirmations != tc.confirmations || len(c.Writes) != cfgCount || len(p.Writes) != otaCount {
					t.Fatalf("closed=%t confirmations=%d config=%d vendor=%d", closed, confirmations, len(c.Writes), len(p.Writes))
				}

				if strings.Contains(log.String(), "Done: ") != (err == nil && tc.transfer) {
					t.Fatal(log.String())
				}
			})
		})
	}
}

func TestLegacyRFEchoUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := firmware.Parse(testkit.TelinkImage(string(firmware.RF), 516))
		if err != nil {
			t.Fatal(err)
		}

		stream := device.Reports(img.Data)
		s, c, p := sessionWith(firmware.RF, 0x7154, 0x1026, 1)
		s.Location = "USB(1)"
		a := s.Attachment

		_, c2, p2 := sessionWith(firmware.RF, 0x7154, 0x1026, 1)
		c.Replies = append(c.Replies, c2.Replies...)
		c.Replies = append(c.Replies, testkit.LegacyModeEcho(1))
		p.Replies = append(p.Replies, p2.Replies...)
		p.Replies = append(p.Replies, testkit.Echo(stream, false).Replies...)
		closed := false
		s.Close = func() { closed = true }

		var log bytes.Buffer

		u := updater{
			link: device.Link{
				Discover: func() (device.Attachment, error) { return a, nil },
				Open: func(device.Attachment) (*device.Session, error) {
					if !closed {
						return s, nil
					}

					next, _, ota := sessionWith(firmware.RF, 0x7154, 0x1026, 1)
					next.Attachment = a
					next.Close = func() {}

					le.PutUint32(ota.Replies[0][8:], img.CRC)

					return next, nil
				},
				Idle:  func() error { return nil },
				Probe: device.Probe,
			},
			out:     &log,
			confirm: func(*firmware.Image) error { return nil },
		}

		if err := u.run(t.Context(), img, true); err != nil {
			t.Fatalf("error %v, log %s", err, log.String())
		}

		cfgCount, otaCount := 5, 2+len(stream)
		if !closed || len(c.Writes) != cfgCount || len(p.Writes) != otaCount {
			t.Fatalf("closed=%t config=%d vendor=%d", closed, len(c.Writes), len(p.Writes))
		}

		if !strings.Contains(log.String(), "Done: rf ") {
			t.Fatal(log.String())
		}
	})
}

func TestMainReturnRejectsUnchangedGeneration(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			main, mode := uint16(0x7228), byte(0)
			if !legacy {
				main, mode = 0x7154, 1
			}

			before, _, _ := sessionWith(firmware.RF, main, 0x1048, mode)

			id, err := device.Probe(t.Context(), before)
			if err != nil {
				t.Fatal(err)
			}

			a := before.Attachment
			opens := 0
			u := updater{
				link: device.Link{
					Discover: func() (device.Attachment, error) { return a, nil },
					Open: func(device.Attachment) (*device.Session, error) {
						opens++
						if opens == 2 {
							if legacy {
								main, mode = 0x7154, 1
							} else {
								main, mode = 0x7228, 0
							}
						}

						next, _, _ := sessionWith(firmware.RF, main, 0x1048, mode)
						next.Close = func() {}

						return next, nil
					},
					Probe: device.Probe,
				},
			}

			_, err = u.checkReturn(t.Context(), a, id, &firmware.Image{Target: firmware.Main, Legacy: legacy})
			if err != nil || opens != 2 {
				t.Fatalf("legacy target %t after %d probes: %v", legacy, opens, err)
			}
		})
	}
}

// An old or unknown SI must neither block a query nor a Main update.
func TestOldSIOnlyWarns(t *testing.T) {
	img, err := firmware.Parse(testkit.MainImage(2000))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		si   [2]byte
		warn bool
	}{
		{[2]byte{0, 0}, true},
		{[2]byte{0x35, 0x18}, true},
		{[2]byte{0x36, 0x05}, false},
		{[2]byte{0xff, 0xff}, false},
	} {
		s, cfg, _ := sessionWith(firmware.RF, 0x7228, 0x1048, 0)
		s.Close = func() {}
		h := cfg.Replies[1]
		h = h[len(h)-32:]
		copy(h[19:], tc.si[:])
		h[31] = testkit.Checksum(h[2:31])

		var log bytes.Buffer

		u := updater{
			link: device.Link{
				Discover: func() (device.Attachment, error) { return s.Attachment, nil },
				Open:     func(device.Attachment) (*device.Session, error) { return s, nil },
				Probe:    device.Probe,
			},
			out:           &log,
			prepareLoader: func(device.Attachment) (mainloader.Waiter, error) { return new(fakeWaiter), nil },
		}

		if err := u.run(t.Context(), img, false); err != nil {
			t.Fatalf("SI %x: %v", tc.si, err)
		}

		if strings.Contains(log.String(), "Warning: SI") != tc.warn {
			t.Errorf("SI %x: %s", tc.si, &log)
		}
	}
}
