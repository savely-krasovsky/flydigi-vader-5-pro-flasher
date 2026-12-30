package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestWrittenExpectedStock(t *testing.T) {
	before3605, _ := compatTestPayload(t)
	before3518 := legacyMockFlash(stock3518Payload(t))

	t.Run("upgrade", func(t *testing.T) {
		checkWrittenStock(t, before3518, os.Getenv("VADER5_SI_3605"))
	})
	t.Run("rollback", func(t *testing.T) {
		checkWrittenStock(t, before3605, getFixture3518(t))
	})
}

func checkWrittenStock(t *testing.T, before []byte, path string) {
	t.Helper()

	target, err := firmware.Read(path)
	if err != nil {
		t.Fatal(err)
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(before))

	want, err := expectedWrittenStock(target, before, hash)
	if err != nil {
		t.Fatal(err)
	}

	prefix, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(want[:firmware.SIFlashSize], prefix) || !bytes.Equal(want[firmware.SIFlashSize:], before[firmware.SIFlashSize:]) {
		t.Fatal("wrong expected bytes")
	}

	if verifiedStockSourceForTarget(want, firmware.SIVersion(target)) || verifiedStockSourceForTarget(before, 0x3517) {
		t.Fatal("same-version update or source-only target accepted")
	}

	if _, err = expectedWrittenStock(target, before, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong hash accepted")
	}

	before[0] ^= 1
	if _, err = expectedWrittenStock(target, before, fmt.Sprintf("%x", sha256.Sum256(before))); err == nil {
		t.Fatal("nonstock backup accepted")
	}
}

func TestWrittenReadOnlyVerification(t *testing.T) {
	expected := make([]byte, physicalFlashSize)
	for i := range expected {
		expected[i] = byte(i * 7)
	}

	transient := errors.New("simulated Win31")
	for _, tc := range []struct {
		name                                            string
		transient, again, mismatch, wrongLoader, detach bool
		ok                                              bool
		reads                                           int
	}{{name: "verified", ok: true, reads: 2048}, {name: "read retry", transient: true, ok: true, reads: 2049}, {name: "repeat failure", transient: true, again: true, reads: 2}, {name: "tail differs", mismatch: true, reads: 2048}, {name: "wrong loader", wrongLoader: true}, {name: "detach", transient: true, detach: true, reads: 1}} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			access := func(_ context.Context, l string, action deviceAction) error {
				if l != "original" {
					t.Fatal("wrong port")
				}

				return action(func(_ context.Context, out bool, c [16]byte, b []byte) error {
					if out {
						t.Fatal("write")
					}

					op := binary.BigEndian.Uint16(c[:2])
					pos := binary.BigEndian.Uint32(c[2:6])

					switch op {
					case 0xfc0a:
						b[0], b[1], b[2] = 0xfc, 0x0a, 3

						id := uint32(0xcd7013)
						if tc.wrongLoader {
							id = 0xcd7213
						}

						le.PutUint32(b[4:8], id)
					case 0xfc14:
						b[0], b[1] = 0xfc, 0x14
						binary.BigEndian.PutUint32(b[2:6], 256)
					case 0xfd05:
						reads++
						if tc.transient && (reads == 1 || (tc.again && reads == 2)) {
							return transient
						}

						copy(b, expected[pos:pos+256])

						if tc.mismatch && pos == physicalFlashSize-256 {
							b[0] ^= 1
						}
					default:
						t.Fatalf("forbidden opcode %#x", op)
					}

					return nil
				}, func(v bool) { t.Fatal("write-enable invoked") }, func() error {
					if tc.detach && reads > 0 {
						return errors.New("attachment lost")
					}

					return nil
				})
			}

			err := verifyWrittenWith(context.Background(), "original", expected, access, func(err error) bool { return errors.Is(err, transient) })
			if (err == nil) != tc.ok || reads != tc.reads {
				t.Fatal(err, reads)
			}
		})
	}
}
