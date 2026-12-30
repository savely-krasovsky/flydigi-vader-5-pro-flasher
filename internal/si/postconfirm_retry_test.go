package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestPostConfirmExactSourceRetry(t *testing.T) {
	expected := make([]byte, physicalFlashSize)
	for i := range expected {
		expected[i] = byte(i*7 + 11)
	}

	transient := errors.New("Win32 error31 simulated")

	for _, tc := range []struct {
		name                                                       string
		first, second, changed, partial, norChange, detach, cancel bool
		ok                                                         bool
		passes                                                     int
		msg                                                        string
	}{
		{name: "single complete pass", ok: true, passes: 1},
		{name: "one transient then full restart", first: true, ok: true, passes: 2},
		{name: "repeat transient", first: true, second: true, passes: 2, msg: "first error"},
		{name: "changed data", changed: true, passes: 1, msg: "physical bytes differ"},
		{name: "untouched byte", partial: true, passes: 1, msg: "physical bytes differ"},
		{name: "changed NOR after transient", first: true, norChange: true, passes: 1, msg: "NOR identity"},
		{name: "lost attachment", first: true, detach: true, passes: 1, msg: "attachment"},
		{name: "cancel", first: true, cancel: true, passes: 1, msg: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			identity := loaderIdentity{norID: 0xcd7013, bufferSize: 256}
			passes, pages := 0, 0
			firstFailed := false
			check := func() error {
				if tc.detach && firstFailed {
					return errors.New("attachment gone")
				}

				return nil
			}
			transfer := func(_ context.Context, out bool, c [16]byte, b []byte) error {
				if out {
					t.Fatal("write command attempted")
				}

				op := binary.BigEndian.Uint16(c[:2])
				pos := binary.BigEndian.Uint32(c[2:6])

				switch op {
				case 0xfc0a:
					b[0], b[1], b[2] = 0xfc, 0x0a, 3

					id := uint32(0xcd7013)
					if tc.norChange && firstFailed {
						id = 0xcd7113
					}

					le.PutUint32(b[4:8], id)
				case 0xfc14:
					b[0], b[1] = 0xfc, 0x14
					binary.BigEndian.PutUint32(b[2:6], 256)
				case 0xfd05:
					if pos == 0 {
						passes++
						pages = 0
					}

					pages++

					mask := byte(0xa5)
					if passes == 2 {
						mask = 0x5a
					}

					for i, v := range expected[pos : pos+256] {
						if b[i] != v^mask {
							t.Fatal("invalid per-byte contrasting prefill")
						}
					}

					if pos == 128*1024 && ((passes == 1 && tc.first) || (passes == 2 && tc.second)) {
						firstFailed = true

						if tc.cancel {
							cancel()
						}

						return transient
					}

					if tc.partial && pos == 256 {
						copy(b[:255], expected[pos:pos+255])
						return nil
					}

					copy(b, expected[pos:pos+256])

					if tc.changed && pos == 256 {
						b[0] ^= 1
					}
				default:
					t.Fatalf("unexpected command %#x", op)
				}

				return nil
			}

			err := confirmBackupStillExact(ctx, transfer, check, &identity, expected, func(err error) bool { return errors.Is(err, transient) })
			if (err == nil) != tc.ok || passes != tc.passes || (!tc.ok && !strings.Contains(fmt.Sprint(err), tc.msg)) {
				t.Fatalf("err=%v passes=%d pages=%d", err, passes, pages)
			}

			if tc.ok && pages != physicalFlashSize/256 {
				t.Fatal("did not completely check source")
			}
		})
	}
}

func TestPostConfirmFullTransactionRetry(t *testing.T) {
	// The complete native mock uses stock references, never attached hardware.
	before, ref := compatTestPayload(t)
	targetPath := getFixture3518(t)
	loaderPath := getFixtureLoader(t)

	target, err := firmware.Read(targetPath)
	if err != nil {
		t.Fatal(err)
	}

	want, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatal(err)
	}

	blob := readFixtureBlob(t, loaderPath)
	transient := errors.New("mock Win31")

	for _, tc := range []struct {
		name                                    string
		retryFails, mismatch, changedID, cancel bool
		ok                                      bool
	}{{name: "recoverable postconfirm error", ok: true}, {name: "second error", retryFails: true}, {name: "source changed", mismatch: true}, {name: "new NOR identity", changedID: true}, {name: "cancelled", cancel: true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			storage := bytes.Clone(before)
			ram := make([]byte, len(blob))
			armed, approved, failed := false, false, false
			writes, passes := 0, 0
			access := func(_ context.Context, _ string, action deviceAction) error {
				return action(func(_ context.Context, out bool, c [16]byte, b []byte) error {
					if err := validateCommand(out, c, b, armed); err != nil {
						t.Fatal(err)
					}

					pos := binary.BigEndian.Uint32(c[2:6])

					op := binary.BigEndian.Uint16(c[:2])
					switch op {
					case 0xfb06:
						copy(ram[pos-loaderAddress:], b)
					case 0xfd07:
						copy(b, ram[pos-loaderAddress:])
					case 0xfb08:
						b[0], b[1] = 0xfb, 0x08
					case 0xfc0a:
						b[0], b[1], b[2] = 0xfc, 0x0a, 3

						id := uint32(0xcd7013)
						if tc.changedID && failed {
							id = 0xcd7113
						}

						le.PutUint32(b[4:8], id)
					case 0xfc14:
						b[0], b[1] = 0xfc, 0x14
						binary.BigEndian.PutUint32(b[2:6], 256)
					case 0xfd05:
						if approved && !armed && writes == 0 {
							if pos == 0 {
								passes++
							}

							if pos == 128*1024 && (passes == 1 || tc.retryFails) {
								failed = true

								if tc.cancel {
									cancel()
								}

								return transient
							}

							if tc.mismatch && passes == 2 && pos == 256 {
								copy(b, storage[pos:pos+256])
								b[0] ^= 1

								return nil
							}
						}

						copy(b, storage[pos:pos+uint32(len(b))])
					case 0xfb01:
						writes++

						copy(storage[pos:pos+sectorSize], bytes.Repeat([]byte{0xff}, sectorSize))

						b[0], b[1] = 0xfb, 0x01
					case 0xfb04:
						writes++

						for i, v := range b {
							if storage[int(pos)+i]&v != v {
								t.Fatal("illegal NOR program")
							}

							storage[int(pos)+i] &= v
						}
					default:
						t.Fatal(op)
					}

					return nil
				}, func(v bool) { armed = v }, func() error { return nil })
			}

			err := flashJob{sourceVersion: 0x3605, loader: blob, target: target, payload: want, reference: ref, save: func(b []byte) error {
				if !bytes.Equal(b, before) {
					t.Fatal("backup differs")
				}

				return nil
			}, confirm: func(*firmware.Image) error { approved = true; return nil }}.run(ctx, "mock", access, func(err error) bool { return errors.Is(err, transient) })
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}

			if tc.ok {
				if writes == 0 || !bytes.Equal(storage[:firmware.SIFlashSize], want) || !bytes.Equal(storage[firmware.SIFlashSize:], before[firmware.SIFlashSize:]) {
					t.Fatal("target mismatch")
				}
			} else if writes != 0 || !strings.Contains(err.Error(), "no flash erase/program") {
				t.Fatal("unexpected mutation or diagnostic", writes, err)
			}
		})
	}
}

func getFixture3518(t *testing.T) string {
	p := os.Getenv("VADER5_SI_3518")
	if p == "" {
		t.Skip("stock 3518 fixture not supplied")
	}

	return p
}

func getFixtureLoader(t *testing.T) string {
	p := os.Getenv("VADER5_OPEN_LOADER")
	if p == "" {
		t.Skip("public loader fixture not supplied")
	}

	return p
}

func readFixtureBlob(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}

	return b
}
