package si

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestOpenWriteGuard(t *testing.T) {
	b := make([]byte, 256)
	for _, tc := range []struct {
		out, enabled bool
		c            [16]byte
		data         []byte
		ok           bool
	}{
		{true, false, loaderCDB(0xfb04, 0, 256, b), b, false},
		{true, true, loaderCDB(0xfb04, 0, 256, b), b, true},
		{true, true, loaderCDB(0xfb04, firmware.SIFlashSize, 256, b), b, false},
		{false, true, loaderCDB(0xfb01, firmware.SIFlashSize, 0, nil), make([]byte, 16), false},
		{false, true, loaderCDB(0xfb02, 0, 0, nil), make([]byte, 16), false},
		{false, true, loaderCDB(0xfc12, 0, 0, nil), make([]byte, 16), false},
		{false, false, loaderCDB(0xfd05, physicalFlashSize-256, 256, nil), b, true},
		{false, false, loaderCDB(0xfd05, physicalFlashSize, 256, nil), b, false},
	} {
		if ok := validateCommand(tc.out, tc.c, tc.data, tc.enabled) == nil; ok != tc.ok {
			t.Fatalf("unexpected CDB guard result for %x", tc.c)
		}
	}
}

func TestOpenWritePlanSimulation(t *testing.T) {
	source, target := make([]byte, physicalFlashSize), make([]byte, firmware.SIFlashSize)
	for i := range source {
		source[i] = byte(i/256 + 1)
	}

	for i := range target {
		target[i] = byte(i/512 + 7)
	}

	if oldpath, newpath, dump := testkit.Stock(t, "si_chip_V3518.ufw"), testkit.Stock(t, "si_chip_V3605.ufw"), os.Getenv("VADER5_NATIVE_SI_3518"); dump != "" {
		old, err := firmware.Read(oldpath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		newimg, err := firmware.Read(newpath)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		source, err = os.ReadFile(dump)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		o, err := firmware.SIPayload(old)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(source) != physicalFlashSize || !bytes.Equal(source[:firmware.SIFlashSize], o) {
			t.Fatal("physical fixture not source image")
		}

		target, err = firmware.SIPayload(newimg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if os.Getenv("VADER5_TEST_SI_REVERSE") == "1" {
			copy(source[:firmware.SIFlashSize], target)
			target = o

			if !verifiedSourceFlash(source, 0x3605) {
				t.Fatal("simulated 3605 prefix mismatch")
			}
		}
	}

	for _, fail := range []int{0, 1, 2, 18, 30, 100, 1000, 2000, 3000, 3500} {
		l := newFakeLoader(t, bytes.Clone(source))
		l.Armed = true
		l.Before = func(c testkit.SICommand, _ []byte) (bool, error) {
			if c.Op != 0xfb01 && c.Op != 0xfb04 && c.Op != 0xfd05 {
				t.Fatal("unexpected physical opcode")
			}

			if c.N == fail {
				return true, errors.New("injected hardware transport failure")
			}

			return false, nil
		}

		err := executePlan(context.Background(), l.Exchange, source, target)
		storage, n := l.Flash, l.Calls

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
