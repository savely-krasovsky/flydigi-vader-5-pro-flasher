package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSIWrittenExpectedStock(t *testing.T) {
	before, _ := compatTestPayload(t)

	target, e := readImage(getFixture3518(t))
	if e != nil {
		t.Fatal(e)
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(before))

	want, e := siExpectedWrittenStock(target, before, hash)
	if e != nil {
		t.Fatal(e)
	}

	prefix, e := siFactoryPayload(target)
	if e != nil {
		t.Fatal(e)
	}

	if !bytes.Equal(want[:siFlashSize], prefix) || !bytes.Equal(want[siFlashSize:], before[siFlashSize:]) {
		t.Fatal("wrong expected bytes")
	}

	if _, e = siExpectedWrittenStock(target, before, strings.Repeat("0", 64)); e == nil {
		t.Fatal("wrong hash accepted")
	}

	before[0] ^= 1
	if _, e = siExpectedWrittenStock(target, before, fmt.Sprintf("%x", sha256.Sum256(before))); e == nil {
		t.Fatal("nonstock backup accepted")
	}
}
func TestSIWrittenReadOnlyVerification(t *testing.T) {
	expected := make([]byte, siPhysicalFlashSize)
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
			access := func(_ context.Context, l string, action func(siExchange, func(bool), func() error) error) error {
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

						if tc.mismatch && pos == siPhysicalFlashSize-256 {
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

			e := verifySIWrittenWith(context.Background(), "original", expected, access, func(e error) bool { return errors.Is(e, transient) })
			if (e == nil) != tc.ok || reads != tc.reads {
				t.Fatal(e, reads)
			}
		})
	}
}
func TestSIWrittenCLI(t *testing.T) {
	c := newCommand(func(_ context.Context, o options) error {
		if o.cmd != "verify-si-written" || o.path != "port" || o.source != "target" || o.output != "prior" || o.backupSHA != "hash" {
			t.Fatal(o)
		}

		return nil
	})
	if e := c.Run(context.Background(), []string{"flasher", "verify-si-written", "--backup-sha256", "hash", "port", "target", "prior"}); e != nil {
		t.Fatal(e)
	}
}
