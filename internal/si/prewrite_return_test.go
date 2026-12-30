package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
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
			if err == nil || resets != tc.count || waits != tc.count || strings.Contains(err.Error(), "original controller returned unchanged") != tc.recovered {
				t.Fatalf("err=%v resets=%d waits=%d", err, resets, waits)
			}
		})
	}
}

// Real public loader and factory UFW are supplied externally; no owner dump,
// no physical transport, no private firmware. The mock rejects any erase or
// program attempt for unknown, declined or lost-attachment inputs.
func TestRefusalMockTransport(t *testing.T) {
	loaderPath, targetPath, sourcePath := os.Getenv("VADER5_OPEN_LOADER"), os.Getenv("VADER5_SI_3518"), os.Getenv("VADER5_SI_3605")
	if loaderPath == "" || targetPath == "" || sourcePath == "" {
		t.Skip("provide local pinned factory/public fixtures")
	}

	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		t.Fatal(err)
	}

	target, err := firmware.Read(targetPath)
	if err != nil {
		t.Fatal(err)
	}

	targetPayload, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatal(err)
	}

	src, err := firmware.Read(sourcePath)
	if err != nil {
		t.Fatal(err)
	}

	payload, err := firmware.SIPayload(src)
	if err != nil {
		t.Fatal(err)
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

			ram := make([]byte, len(blob))
			readN, checks, confirms := 0, 0, 0
			p := filepath.Join(t.TempDir(), "private.bin")

			d, err := prepareBackupDestination(p)
			if err != nil {
				t.Fatal(err)
			}
			defer d.close()

			access := func(ctx context.Context, location string, action deviceAction) error {
				return action(func(_ context.Context, out bool, c [16]byte, b []byte) error {
					op := binary.BigEndian.Uint16(c[:2])
					pos := binary.BigEndian.Uint32(c[2:6])

					switch op {
					case 0xfb06:
						copy(ram[pos-loaderAddress:], b)
					case 0xfd07:
						copy(b, ram[pos-loaderAddress:])
					case 0xfb08:
						if !bytes.Equal(ram, blob) {
							t.Fatal("loader mismatch")
						}

						b[0], b[1] = 0xfb, 0x08
					case 0xfc0a:
						b[0], b[1], b[2] = 0xfc, 0x0a, 3
						le.PutUint32(b[4:8], 0xcd7013)
					case 0xfc14:
						b[0], b[1] = 0xfc, 0x14
						binary.BigEndian.PutUint32(b[2:6], 256)
					case 0xfd05:
						readN++
						if tc.readFail && readN == 23 {
							return errors.New("read failure")
						}

						if tc.partial && pos == 256 {
							copy(b[:1], full[pos:])
							return nil
						}

						copy(b, full[pos:pos+uint32(len(b))])

						if tc.changeAfterConfirm && readN > 4096 && pos == 0 {
							b[0] ^= 1
						}
					default:
						t.Fatalf("unexpected command %#x", op)
					}

					return nil
				}, func(on bool) {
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
			}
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
