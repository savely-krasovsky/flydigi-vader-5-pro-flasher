package main

import (
	"hash/crc32"
	"testing"
)

// A synthetic test fixture, never a bootable image.
func fixture(kind target, n int) []byte {
	b := make([]byte, n)
	copy(b[6:], "\x5d\x02KNLT")
	le.PutUint32(b[12:], 0x00880010)
	le.PutUint32(b[20:], 0x8278)
	le.PutUint32(b[24:], uint32(n))
	copy(b[40:], f5Device)
	copy(b[70:], f5Config)
	copy(b[120:], otaDescriptor(kind))
	seal(b)

	return b
}

func seal(b []byte) {
	le.PutUint32(b[len(b)-4:], ^crc32.ChecksumIEEE(b[:len(b)-4]))
}

func TestImage(t *testing.T) {
	for kind, limit := range map[target]int{rf: 0xa000, dongle: 0xf000} {
		b := fixture(kind, limit-12)

		img, err := parseImage(b)
		if err != nil || img.target != kind {
			t.Fatalf("%s: %v", kind, err)
		}

		b[300] ^= 1
		if _, err := parseImage(b); err == nil {
			t.Error("accepted invalid CRC")
		}

		if _, err := parseImage(fixture(kind, limit+4)); err == nil {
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
		"both":      func(b []byte) { copy(b[160:], otaDescriptor(dongle)) },
		"duplicate": func(b []byte) { copy(b[160:], otaDescriptor(rf)) },
	} {
		t.Run(name, func(t *testing.T) {
			b := fixture(rf, 516)
			mutate(b)
			seal(b)

			if _, err := parseImage(b); err == nil {
				t.Error("accepted malformed image with recalculated CRC")
			}
		})
	}

	for _, n := range []int{0, 4, 35, 36, 500, 512, slotSize + 4} {
		if _, err := parseImage(make([]byte, n)); err == nil {
			t.Errorf("accepted %d zero bytes", n)
		}
	}
}
