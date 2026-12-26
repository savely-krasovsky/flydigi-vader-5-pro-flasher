package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestOpenWriteGuard(t *testing.T) {
	b := make([]byte, 256)
	for _, tc := range []struct {
		out, enabled bool
		c            [16]byte
		data         []byte
		ok           bool
	}{
		{true, false, siOpenCDB(0xfb04, 0, 256, b), b, false},
		{true, true, siOpenCDB(0xfb04, 0, 256, b), b, true},
		{true, true, siOpenCDB(0xfb04, firmware.SIFlashSize, 256, b), b, false},
		{false, true, siOpenCDB(0xfb01, firmware.SIFlashSize, 0, nil), make([]byte, 16), false},
		{false, true, siOpenCDB(0xfb02, 0, 0, nil), make([]byte, 16), false},
		{false, true, siOpenCDB(0xfc12, 0, 0, nil), make([]byte, 16), false},
		{false, false, siOpenCDB(0xfd05, siPhysicalFlashSize-256, 256, nil), b, true},
		{false, false, siOpenCDB(0xfd05, siPhysicalFlashSize, 256, nil), b, false},
	} {
		if ok := validateSIOpenCommand(tc.out, tc.c, tc.data, tc.enabled) == nil; ok != tc.ok {
			t.Fatalf("unexpected CDB guard result for %x", tc.c)
		}
	}
}

func TestOpenWritePlanSimulation(t *testing.T) {
	source, target := make([]byte, siPhysicalFlashSize), make([]byte, firmware.SIFlashSize)
	for i := range source {
		source[i] = byte(i/256 + 1)
	}

	for i := range target {
		target[i] = byte(i/512 + 7)
	}

	if oldpath, newpath, dump := os.Getenv("VADER5_SI_3518"), os.Getenv("VADER5_SI_3605"), os.Getenv("VADER5_NATIVE_SI_3518"); oldpath != "" && newpath != "" && dump != "" {
		old, err := firmware.Read(oldpath)
		if err != nil {
			t.Fatal(err)
		}

		newimg, err := firmware.Read(newpath)
		if err != nil {
			t.Fatal(err)
		}

		source, err = os.ReadFile(dump)
		if err != nil {
			t.Fatal(err)
		}

		o, err := firmware.SIPayload(old)
		if err != nil {
			t.Fatal(err)
		}

		if len(source) != siPhysicalFlashSize || !bytes.Equal(source[:firmware.SIFlashSize], o) {
			t.Fatal("physical fixture not source image")
		}

		target, err = firmware.SIPayload(newimg)
		if err != nil {
			t.Fatal(err)
		}

		if os.Getenv("VADER5_TEST_SI_REVERSE") == "1" {
			copy(source[:firmware.SIFlashSize], target)
			target = o

			if !verifiedSISourceFlash(source, 0x3605) {
				t.Fatal("simulated 3605 prefix mismatch")
			}
		}
	}

	for _, fail := range []int{0, 1, 2, 18, 30, 100, 1000, 2000, 3000, 3500} {
		storage := bytes.Clone(source)
		n := 0

		err := executeSIOpenPlan(context.Background(), func(_ context.Context, out bool, c [16]byte, b []byte) error {
			n++

			if err := validateSIOpenCommand(out, c, b, true); err != nil {
				t.Fatal(err)
			}

			if n == fail {
				return errors.New("injected hardware transport failure")
			}

			addr := int(binary.BigEndian.Uint32(c[2:6]))
			switch binary.BigEndian.Uint16(c[:2]) {
			case 0xfb01:
				copy(storage[addr:addr+4096], bytes.Repeat([]byte{0xff}, 4096))

				b[0], b[1] = 0xfb, 0x01
			case 0xfb04:
				for i, v := range b {
					if storage[addr+i]&v != v {
						t.Fatal("program attempted 0->1 without erase")
					}

					storage[addr+i] &= v
				}
			case 0xfd05:
				copy(b, storage[addr:addr+len(b)])
			default:
				t.Fatal("unexpected physical opcode")
			}

			return nil
		}, source, target)
		if !bytes.Equal(storage[firmware.SIFlashSize:], source[firmware.SIFlashSize:]) {
			t.Fatal("protected tail changed")
		}

		if fail == 0 {
			if err != nil || !bytes.Equal(storage[:firmware.SIFlashSize], target) {
				t.Fatalf("native writer simulation failed at %d: %v", n, err)
			}
		} else if err == nil || n != fail {
			t.Fatalf("did not stop after injected failure %d: %d %v", fail, n, err)
		}
	}
}
