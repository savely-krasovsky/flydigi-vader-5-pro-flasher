package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestMainTransition(t *testing.T) {
	img, err := parseImage(testkit.MainImage(2000))
	if err != nil {
		t.Fatal(err)
	}

	a := attachment{kind: rf}

	id := identity{main: 0x7154, version: 0x1026}
	if err := checkTransition(a, id, img); err == nil || !strings.Contains(err.Error(), "update rf") {
		t.Fatalf("legacy Main with old RF accepted: %v", err)
	}

	id.version = 0x1048
	if err := checkTransition(a, id, img); err != nil {
		t.Fatal(err)
	}

	img.legacy = true

	id.version = 0x1026
	if err := checkTransition(a, id, img); err != nil {
		t.Fatalf("legacy Main image blocked: %v", err)
	}

	img.legacy = false
	if err := checkTransition(attachment{kind: dongle}, id, img); err != nil {
		t.Fatalf("receiver checked as wired Main update: %v", err)
	}
}

func TestUpdate(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		kind                  target
		failure               string
		confirmations, probes int
		transfer              bool
	}{
		{"dry run", rf, "", 0, 1, false},
		{"same CRC", dongle, "", 0, 1, false},
		{"app running", dongle, "busy", 0, 1, false},
		{"cancel", rf, "cancelled", 1, 1, false},
		{"unplugged", rf, "USB attachment changed", 1, 1, false},
		{"swapped board", dongle, "before update", 1, 2, false},
		{"wired", rf, "", 1, 2, true},
		{"receiver", dongle, "", 1, 2, true},
		{"wrong port", rf, "different USB port", 1, 2, true},
		{"wrong board", dongle, "board identity", 1, 2, true},
		{"old image", rf, "could not verify", 1, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				img, err := parseImage(testkit.TelinkImage(string(tc.kind), 516))
				if err != nil {
					t.Fatal(err)
				}

				stream := reports(img.data)
				s, c, p := currentSession(tc.kind)
				s.location = "USB(1)"
				a := s.attachment

				_, c2, p2 := currentSession(tc.kind)
				switch tc.name {
				case "same CRC":
					le.PutUint32(p.Replies[0][8:], img.crc)
				case "swapped board":
					c2.Replies[2] = testkit.Reply(4, 0x14, 0x20, 99)
				}

				c.Replies = append(c.Replies, c2.Replies...)
				c.Replies = append(c.Replies, testkit.Reply(0x1f, 0))
				p.Replies = append(p.Replies, p2.Replies...)
				p.Replies = append(p.Replies, testkit.Echo(stream, false).Replies...)
				closed := false
				s.close = func() {
					closed = true

					if tc.name == "wrong port" {
						a.location = "USB(2)"
					}
				}

				var log bytes.Buffer

				confirmations := 0
				u := updater{
					out:      &log,
					discover: func() (attachment, error) { return a, nil },
					open: func(attachment) (*session, error) {
						if !closed {
							return s, nil
						}

						next, cfg, ota := currentSession(tc.kind)
						next.attachment = a
						next.close = func() {}

						if tc.name == "wrong board" {
							cfg.Replies[2] = testkit.Reply(4, 0x14, 0x20, 98)
						}

						if tc.name != "old image" {
							le.PutUint32(ota.Replies[0][8:], img.crc)
						}

						return next, nil
					},
					ensureIdle: func() error {
						if tc.name == "app running" {
							return errors.New("busy")
						}

						return nil
					},
					confirm: func(*image) error {
						confirmations++

						if tc.name == "cancel" {
							return errors.New("cancelled")
						}

						if tc.name == "unplugged" {
							a.otaPath = "different"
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

					if tc.kind == rf {
						cfgCount++
					}
				}

				if !closed || confirmations != tc.confirmations || len(c.Writes) != cfgCount || len(p.Writes) != otaCount {
					t.Fatalf("closed=%t confirmations=%d config=%d vendor=%d", closed, confirmations, len(c.Writes), len(p.Writes))
				}

				if strings.Contains(log.String(), "Verified ") != (err == nil && tc.transfer) {
					t.Fatal(log.String())
				}
			})
		})
	}
}

func TestLegacyRFEchoUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := parseImage(testkit.TelinkImage(string(rf), 516))
		if err != nil {
			t.Fatal(err)
		}

		stream := reports(img.data)
		s, c, p := sessionWith(rf, 0x7154, 0x1026, 1)
		s.location = "USB(1)"
		a := s.attachment

		_, c2, p2 := sessionWith(rf, 0x7154, 0x1026, 1)
		c.Replies = append(c.Replies, c2.Replies...)
		c.Replies = append(c.Replies, testkit.LegacyModeEcho(1))
		p.Replies = append(p.Replies, p2.Replies...)
		p.Replies = append(p.Replies, testkit.Echo(stream, false).Replies...)
		closed := false
		s.close = func() { closed = true }

		var log bytes.Buffer

		u := updater{
			out:      &log,
			discover: func() (attachment, error) { return a, nil },
			open: func(attachment) (*session, error) {
				if !closed {
					return s, nil
				}

				next, _, ota := sessionWith(rf, 0x7154, 0x1026, 1)
				next.attachment = a
				next.close = func() {}

				le.PutUint32(ota.Replies[0][8:], img.crc)

				return next, nil
			},
			ensureIdle: func() error { return nil },
			confirm:    func(*image) error { return nil },
		}

		if err := u.run(t.Context(), img, true); err != nil {
			t.Fatalf("error %v, log %s", err, log.String())
		}

		cfgCount, otaCount := 5, 2+len(stream)
		if !closed || len(c.Writes) != cfgCount || len(p.Writes) != otaCount {
			t.Fatalf("closed=%t config=%d vendor=%d", closed, len(c.Writes), len(p.Writes))
		}

		if !strings.Contains(log.String(), "Verified rf ") {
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

			before, _, _ := sessionWith(rf, main, 0x1048, mode)

			id, err := probe(t.Context(), before)
			if err != nil {
				t.Fatal(err)
			}

			a := before.attachment
			opens := 0
			u := updater{
				discover: func() (attachment, error) { return a, nil },
				open: func(attachment) (*session, error) {
					opens++
					if opens == 2 {
						if legacy {
							main, mode = 0x7154, 1
						} else {
							main, mode = 0x7228, 0
						}
					}

					next, _, _ := sessionWith(rf, main, 0x1048, mode)
					next.close = func() {}

					return next, nil
				},
			}

			_, err = u.checkReturn(t.Context(), a, id, &image{target: mainChip, legacy: legacy})
			if err != nil || opens != 2 {
				t.Fatalf("legacy target %t after %d probes: %v", legacy, opens, err)
			}
		})
	}
}

// An old or unknown SI must neither block a query nor a Main update.
func TestOldSIOnlyWarns(t *testing.T) {
	img, err := parseImage(testkit.MainImage(2000))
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
		s, cfg, _ := sessionWith(rf, 0x7228, 0x1048, 0)
		s.close = func() {}
		h := cfg.Replies[1]
		h = h[len(h)-32:]
		copy(h[19:], tc.si[:])
		h[31] = testkit.Checksum(h[2:31])

		var log bytes.Buffer

		u := updater{
			out:           &log,
			discover:      func() (attachment, error) { return s.attachment, nil },
			open:          func(attachment) (*session, error) { return s, nil },
			prepareLoader: func(attachment) (loaderWaiter, error) { return new(fakeWaiter), nil },
		}

		if err := u.run(t.Context(), img, false); err != nil {
			t.Fatalf("SI %x: %v", tc.si, err)
		}

		if strings.Contains(log.String(), "Warning: SI") != tc.warn {
			t.Errorf("SI %x: %s", tc.si, &log)
		}
	}
}
