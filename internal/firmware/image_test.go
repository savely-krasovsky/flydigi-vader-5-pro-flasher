package firmware

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestImage(t *testing.T) {
	for kind, limit := range map[Target]int{RF: 0xa000, Dongle: 0xf000} {
		b := testkit.TelinkImage(string(kind), limit-12)

		img, err := Parse(b)
		if err != nil || img.Target != kind {
			t.Fatalf("%s: %v", kind, err)
		}

		b[300] ^= 1
		if _, err := Parse(b); err == nil {
			t.Error("accepted invalid CRC")
		}

		if _, err := Parse(testkit.TelinkImage(string(kind), limit+4)); err == nil {
			t.Fatal("overlap with settings flash")
		}
	}

	for name, mutate := range map[string]func([]byte){
		"marker":    func(b []byte) { b[8] = 0 },
		"length":    func(b []byte) { b[24]++ },
		"boot":      func(b []byte) { b[14] = 0 },
		"RAM":       func(b []byte) { b[12] = 0xff },
		"USB ID":    func(b []byte) { b[48] ^= 1 },
		"config":    func(b []byte) { b[71] = 0 },
		"no OTA":    func(b []byte) { b[121] = 0 },
		"both":      func(b []byte) { copy(b[160:], otaDescriptor(Dongle)) },
		"duplicate": func(b []byte) { copy(b[160:], otaDescriptor(RF)) },
	} {
		t.Run(name, func(t *testing.T) {
			b := testkit.TelinkImage(string(RF), 516)
			mutate(b)
			testkit.SealTelink(b)

			if _, err := Parse(b); err == nil {
				t.Error("accepted malformed image with recalculated CRC")
			}
		})
	}

	for _, n := range []int{0, 4, 35, 36, 500, 512, slotSize + 4} {
		if _, err := Parse(make([]byte, n)); err == nil {
			t.Errorf("accepted %d zero bytes", n)
		}
	}
}

func TestMainImage(t *testing.T) {
	img, err := Parse(testkit.MainImage(MainLimit))
	if err != nil || img.Target != Main || img.Target.Connection() != RF {
		t.Fatalf("%+v, %v", img, err)
	}

	for _, n := range []int{MainLimit + 2, 2001} {
		if _, err := Parse(testkit.MainImage(n)); err == nil {
			t.Errorf("accepted %d bytes", n)
		}
	}

	for name, mutate := range map[string]func([]byte){
		"stack":      func(b []byte) { b[3] = 0x08 },
		"alignment":  func(b []byte) { b[0]++ },
		"thumb":      func(b []byte) { b[4]-- },
		"low reset":  func(b []byte) { le.PutUint32(b[4:], 0x08000101) },
		"high reset": func(b []byte) { le.PutUint32(b[4:], MainBase+2001) },
		"model":      func(b []byte) { b[0x200] = 'k' },
		"loader":     func(b []byte) { b[bytes.Index(b, LoaderDevice)+8]++ },
	} {
		b := testkit.MainImage(2000)
		mutate(b)

		if _, err := Parse(b); err == nil {
			t.Errorf("accepted wrong %s", name)
		}
	}
}

func TestFactoryMainLegacy(t *testing.T) {
	path := os.Getenv("VADER5_MAIN_7154")
	if path == "" {
		t.Skip("set VADER5_MAIN_7154 to the stock .bin")
	}

	img, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}

	if img.Target != Main || !img.Legacy ||
		fmt.Sprintf("%x", img.Digest) != "3b81a4ad188da14afd97384dae24f5bbd1e1434468a850ec5555eaf1fa3c637d" {
		t.Fatal("wrong legacy factory image")
	}
}
