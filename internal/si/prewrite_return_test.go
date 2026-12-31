package si

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestRefusalRecovery(t *testing.T) {
	a := device.Attachment{Kind: firmware.RF, Location: "original-port"}
	id := device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048, CRC: 123, UID: [13]byte{1, 2}}

	for _, tc := range []struct {
		name                                 string
		failure                              error
		cancelled, timeout, wrong, recovered bool
		count                                int
	}{
		{"unknown exact read", &preWriteRefusal{errors.New("unknown"), true}, false, false, false, true, 1},
		{"reset timeout but same identity", &preWriteRefusal{errors.New("unknown"), true}, false, true, false, true, 1},
		{"wrong return", &preWriteRefusal{errors.New("unknown"), true}, false, true, true, false, 1},
		{"save failure", &preWriteRefusal{errors.New("disk"), false}, false, false, false, true, 1},
		{"cancel before restart", &preWriteRefusal{errors.New("unknown"), true}, true, false, false, false, 0},
		{"uncertain write", errors.New("write failed"), false, false, false, false, 0},
		{"read failed", errors.New("read failed"), false, false, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			if tc.cancelled {
				cancel()
			}

			resets, waits := 0, 0

			err := recoverRefusal(ctx, a, id, tc.failure, func(_ context.Context, l string) error {
				resets++

				if l != a.Location {
					t.Fatal("wrong port")
				}

				if tc.timeout {
					return errors.New("semaphore timeout")
				}

				return nil
			}, func(_ context.Context, got device.Attachment, old device.Identity) error {
				waits++

				if got != a || old != id {
					t.Fatal("wrong identity")
				}

				if tc.wrong {
					return errors.New("wrong board")
				}

				return nil
			})
			if err == nil || resets != tc.count || waits != tc.count || strings.Contains(err.Error(), "the controller is back unchanged") != tc.recovered {
				t.Fatalf("err=%v resets=%d waits=%d", err, resets, waits)
			}
		})
	}
}

// Real public loader and factory UFW are supplied externally; no owner dump,
// no physical transport, no private firmware. The mock rejects any erase or
// program attempt for unknown, declined or lost-attachment inputs.
func TestRefusalMockTransport(t *testing.T) {
	loaderPath, targetPath, sourcePath := testkit.Stock(t, "br23loader.bin"), testkit.Stock(t, "si_chip_V3518.ufw"), testkit.Stock(t, "si_chip_V3605.ufw")

	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	target, err := firmware.Read(targetPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	targetPayload, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	src, err := firmware.Read(sourcePath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	payload, err := firmware.SIPayload(src)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, tc := range []struct {
		name                                                                                string
		modified, readFail, partial, saveFail, checkFail, cancelConfirm, changeAfterConfirm bool
		typed, saved                                                                        bool
		confirmCalls                                                                        int
	}{
		{name: "unknown", modified: true, typed: true, saved: true},
		{name: "unknown backup failed", modified: true, saveFail: true, typed: true},
		{name: "read fails", readFail: true},
		{name: "partial read", partial: true},
		{name: "identity check fails", checkFail: true},
		{name: "confirmation declined", typed: true, saved: true, confirmCalls: 1},
		{name: "context cancelled at confirmation", cancelConfirm: true, saved: true, confirmCalls: 1},
		{name: "changed after confirmation", changeAfterConfirm: true, saved: true, confirmCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			full := bytes.Repeat([]byte{0x71}, physicalFlashSize)
			copy(full, payload)

			if tc.modified {
				full[0] ^= 1
			}

			l := newFakeLoader(t, full)
			l.Blob = blob
			checks, confirms := 0, 0
			p := filepath.Join(t.TempDir(), "private.bin")

			d, err := prepareBackupDestination(p)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer d.close()

			l.Before = func(c testkit.SICommand, b []byte) (bool, error) {
				if c.Op != 0xfd05 {
					return false, nil
				}

				if tc.readFail && l.Reads == 23 {
					return true, errors.New("read failure")
				}

				if tc.partial && c.Addr == 256 {
					copy(b[:1], full[c.Addr:])
					return true, nil
				}

				return false, nil
			}
			l.After = func(c testkit.SICommand, b []byte) error {
				if c.Op == 0xfd05 && tc.changeAfterConfirm && l.Reads > 4096 && c.Addr == 0 {
					b[0] ^= 1
				}

				return nil
			}

			access := fakeAccess(l, func(on bool) {
				if on {
					t.Fatal("write enabled after refusal")
				}
			}, func() error {
				checks++

				if tc.checkFail {
					return errors.New("attachment changed")
				}

				return nil
			})

			failure := flashJob{sourceVersion: 0x3605, loader: blob, target: target, payload: targetPayload, save: func(b []byte) error {
				if tc.saveFail {
					return errors.New("disk full")
				}

				return d.save(b)
			}, confirm: func(*firmware.Image) error {
				confirms++

				if tc.cancelConfirm {
					cancel()
				}

				if tc.changeAfterConfirm {
					return nil
				}

				return errors.New("declined")
			}}.run(ctx, "port", access, retryablePrewriteRead)

			var refusal *preWriteRefusal
			if failure == nil || errors.As(failure, &refusal) != tc.typed || confirms != tc.confirmCalls {
				t.Fatalf("failure=%v typed=%t confirms=%d checks=%d", failure, refusal != nil, confirms, checks)
			}

			back, err := os.ReadFile(p)
			if tc.saved {
				if err != nil || !bytes.Equal(back, full) {
					t.Fatalf("backup missing or different: %v", err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("unexpected backup")
			}

			if refusal != nil && refusal.backupSaved != tc.saved {
				t.Fatal("incorrect backup status")
			}
		})
	}
}
