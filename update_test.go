package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
)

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
				img, err := parseImage(fixture(tc.kind, 516))
				if err != nil {
					t.Fatal(err)
				}

				stream := reports(img.data)
				s, c, p := probeSession(tc.kind)
				s.location = "USB(1)"
				a := s.attachment

				_, c2, p2 := probeSession(tc.kind)
				switch tc.name {
				case "same CRC":
					le.PutUint32(p.replies[0][8:], img.crc)
				case "swapped board":
					c2.replies[2] = reply(4, 0x14, 0x20, 99)
				}

				c.replies = append(c.replies, c2.replies...)
				c.replies = append(c.replies, reply(0x1f, 0))
				p.replies = append(p.replies, p2.replies...)
				p.replies = append(p.replies, echo(stream, false).replies...)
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

						next, cfg, ota := probeSession(tc.kind)
						next.attachment = a
						next.close = func() {}

						if tc.name == "wrong board" {
							cfg.replies[2] = reply(4, 0x14, 0x20, 98)
						}

						if tc.name != "old image" {
							le.PutUint32(ota.replies[0][8:], img.crc)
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

				if !closed || confirmations != tc.confirmations || len(c.writes) != cfgCount || len(p.writes) != otaCount {
					t.Fatalf("closed=%t confirmations=%d config=%d vendor=%d", closed, confirmations, len(c.writes), len(p.writes))
				}

				if strings.Contains(log.String(), "Verified ") != (err == nil && tc.transfer) {
					t.Fatal(log.String())
				}
			})
		})
	}
}
