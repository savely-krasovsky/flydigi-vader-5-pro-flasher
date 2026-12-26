package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func sealUFWHeader(b []byte) {
	h := ufwDecode(b[:ufwHeaderSize])
	le.PutUint16(h[2:], ufwCRC(b[ufwHeaderSize:ufwHeaderSize+ufwEntries*ufwEntrySize]))
	le.PutUint16(h, ufwCRC(h[2:]))
	copy(b, ufwDecode(h))
}

func editUFWEntry(b []byte, i int, edit func([]byte)) {
	off := ufwHeaderSize + i*ufwEntrySize
	row := ufwDecode(b[off : off+ufwEntrySize])
	edit(row)
	copy(b[off:], ufwDecode(row))
	sealUFWHeader(b)
}

func ufwFixture() []byte {
	// Deliberately nonbootable synthetic data; not a redistribution of firmware.
	types := [...]uint16{0, 2, 52, 100, 251, 161, 255}
	names := [...]string{"flash.bin", "info.log", "isd_config.ini", "ota.bin", "script.ver", "blimit.bin", "tail.bin"}
	b := make([]byte, 1024+siFlashSize+4*16+64)
	h := make([]byte, ufwHeaderSize)
	le.PutUint32(h[4:], uint32(len(b)))
	le.PutUint16(h[8:], ufwEntries)
	copy(h[16:], "AC695X")
	copy(b, ufwDecode(h))

	flash := b[1024 : 1024+siFlashSize]
	fh := make([]byte, 32)
	le.PutUint32(fh[8:], 520192)
	copy(flash, ufwDecode(fh))
	copy(flash[16:], "FG_F500_0082")

	fh = ufwDecode(flash[:32])
	le.PutUint16(fh, ufwCRC(fh[2:]))
	copy(flash[:2], ufwDecode(fh[:2]))

	tail := b[len(b)-64:]
	le.PutUint16(tail[32:], ufwCRC(tail[:32]))
	seed := ufwTailSeed(tail[:32])

	off := 1024

	for i, typ := range types {
		n := 16

		switch i {
		case 0:
			n = siFlashSize
		case 1:
			n = 0
		case 6:
			n = 64
		}

		row := make([]byte, ufwEntrySize)
		le.PutUint16(row, typ)
		le.PutUint16(row[2:], uint16(i))
		le.PutUint16(row[4:], ufwCRC(b[off:off+n]))
		le.PutUint32(row[8:], uint32(off))
		le.PutUint32(row[12:], uint32(n))
		le.PutUint32(row[16:], uint32(n))

		if i == 2 || i == 4 || i == 5 {
			le.PutUint32(row[24:], uint32(n))
			copy(b[off:off+n], ufwRegion(b[off:off+n], seed, uint32(off)))
		}

		copy(row[64:], names[i])
		copy(b[ufwHeaderSize+i*ufwEntrySize:], ufwDecode(row))

		off += n
	}

	sealUFWHeader(b)

	return b
}

func TestUFWStructure(t *testing.T) {
	if _, err := parseUFW(ufwFixture()); err != nil {
		t.Fatal(err)
	}

	if _, err := parseImage(ufwFixture()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("unverified image accepted: %v", err)
	}

	for name, mutate := range map[string]func([]byte){
		"header CRC":       func(b []byte) { b[1] ^= 1 },
		"table CRC":        func(b []byte) { b[ufwHeaderSize] ^= 1 },
		"payload CRC":      func(b []byte) { b[1024+64] ^= 1 },
		"offset overflow":  func(b []byte) { editUFWEntry(b, 0, func(r []byte) { le.PutUint32(r[8:], 0xffffffff) }) },
		"size overflow":    func(b []byte) { editUFWEntry(b, 0, func(r []byte) { le.PutUint32(r[12:], 0xffffffff) }) },
		"padding overflow": func(b []byte) { editUFWEntry(b, 2, func(r []byte) { le.PutUint32(r[16:], 0xffffffff) }) },
		"duplicate name":   func(b []byte) { editUFWEntry(b, 2, func(r []byte) { copy(r[64:], "flash.bin\x00") }) },
		"wrong target": func(b []byte) {
			f := b[1024 : 1024+siFlashSize]
			f[16] = 'X'
			fh := ufwDecode(f[:32])
			le.PutUint16(fh, ufwCRC(fh[2:]))
			copy(f[:2], ufwDecode(fh[:2]))
			editUFWEntry(b, 0, func(r []byte) { le.PutUint16(r[4:], ufwCRC(f)) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := ufwFixture()
			mutate(b)

			if _, err := parseUFW(b); err == nil {
				t.Fatal("malformed container accepted")
			}
		})
	}

	b := ufwFixture()
	for _, n := range []int{0, 63, 64, 623, 1024, len(b) - 1} {
		if _, err := parseUFW(b[:n]); err == nil {
			t.Fatalf("truncated UFW of length %d accepted", n)
		}
	}
}

func TestFactorySI(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want uint16
	}{
		{"VADER5_SI_3518", 0x3518},
		{"VADER5_SI_3605", 0x3605},
	} {
		t.Run(tc.env, func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Skip("set " + tc.env + " to the stock UFW")
			}

			img, err := readImage(path)
			if err != nil {
				t.Fatal(err)
			}

			if img.target != siChip || siVersion(img) != tc.want {
				t.Fatal("wrong SI target or version")
			}

			// A mutation in scrambled metadata must fail its CRC and the
			// whole-container SHA-256 allowlist.
			b := bytes.Clone(img.data)
			row := ufwDecode(b[ufwHeaderSize+2*ufwEntrySize : ufwHeaderSize+3*ufwEntrySize])
			b[le.Uint32(row[8:])] ^= 1

			if _, err := parseSI(b); err == nil {
				t.Fatal("modified factory metadata accepted")
			}
		})
	}
}
