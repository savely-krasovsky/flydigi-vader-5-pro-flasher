package firmware

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func sealUFWHeader(b []byte) {
	h := ufwDecode(b[:ufwHeaderSize])
	le.PutUint16(h[2:], UFWCRC(b[ufwHeaderSize:ufwHeaderSize+ufwEntries*ufwEntrySize]))
	le.PutUint16(h, UFWCRC(h[2:]))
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
	flash := make([]byte, SIFlashSize)
	fh := make([]byte, 32)
	le.PutUint32(fh[8:], 520192)
	copy(flash, ufwDecode(fh))
	copy(flash[16:], "FG_F500_0082")

	fh = ufwDecode(flash[:32])
	le.PutUint16(fh, UFWCRC(fh[2:]))
	copy(flash[:2], ufwDecode(fh[:2]))

	tail := make([]byte, 64)
	copy(tail, "test descriptor")
	le.PutUint16(tail[32:], UFWCRC(tail[:32]))

	return buildTestUFW([ufwEntries][]byte{
		flash, nil, []byte("test config"), make([]byte, 65), []byte("test script"), make([]byte, 144), tail,
	})
}

// Only rebuild the envelope. The flash image, blimit and tail are inputs,
// just like the other file bodies. No header, table or padding is reused.
func buildTestUFW(parts [ufwEntries][]byte) []byte {
	files := [ufwEntries]struct {
		typ    uint16
		name   string
		masked bool
	}{
		{0, "flash.bin", false},
		{2, "info.log", false},
		{52, "isd_config.ini", true},
		{100, "ota.bin", false},
		{251, "script.ver", true},
		{161, "blimit.bin", true},
		{255, "tail.bin", false},
	}
	b := bytes.Repeat([]byte{0xff}, 1024)
	seed := ufwTailSeed(parts[ufwEntries-1][:32])

	for i, file := range files {
		body := parts[i]
		off := uint32(len(b))
		block := bytes.Repeat([]byte{0xff}, (len(body)+31)&^31)
		copy(block, body)

		row := make([]byte, ufwEntrySize)
		le.PutUint16(row, file.typ)
		le.PutUint16(row[2:], uint16(i))
		le.PutUint16(row[4:], UFWCRC(body))
		le.PutUint32(row[8:], off)
		le.PutUint32(row[12:], uint32(len(body)))
		le.PutUint32(row[16:], uint32(len(block)))
		copy(row[64:], file.name)

		if file.masked {
			le.PutUint32(row[24:], uint32(len(block)))
			block = UFWRegion(block, seed, off)
		}

		copy(b[ufwHeaderSize+i*ufwEntrySize:], ufwDecode(row))
		b = append(b, block...)
	}

	h := make([]byte, ufwHeaderSize)
	le.PutUint32(h[4:], uint32(len(b)))
	le.PutUint16(h[8:], ufwEntries)
	copy(h[10:16], []byte{4, 0, 0, 2, 0, 0}) // Same in the 3518 and 3605 headers.
	copy(h[16:], "AC695X")
	copy(b, ufwDecode(h))
	sealUFWHeader(b)

	return b
}

// Read file bodies only after parseUFW has checked all ranges and CRCs.
func checkUFWRebuild(t *testing.T, b []byte) {
	t.Helper()

	seed := ufwTailSeed(b[len(b)-64:])

	var parts [ufwEntries][]byte
	for i := range parts {
		start := ufwHeaderSize + i*ufwEntrySize
		row := ufwDecode(b[start : start+ufwEntrySize])
		off, size := le.Uint32(row[8:]), le.Uint32(row[12:])
		parts[i] = b[off : off+size]

		if le.Uint32(row[24:]) != 0 {
			parts[i] = UFWRegion(parts[i], seed, off)
		}
	}

	rebuilt := buildTestUFW(parts)
	if !bytes.Equal(rebuilt, b) {
		t.Fatal("rebuilding the UFW from its seven file bodies changed the container")
	}
}

func TestUFWStructure(t *testing.T) {
	fixture := ufwFixture()
	if _, err := parseUFW(fixture); err != nil {
		t.Fatal(err)
	}

	checkUFWRebuild(t, fixture)

	if _, err := Parse(fixture); err == nil || !strings.Contains(err.Error(), "SHA-256") {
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
			f := b[1024 : 1024+SIFlashSize]
			f[16] = 'X'
			fh := ufwDecode(f[:32])
			le.PutUint16(fh, UFWCRC(fh[2:]))
			copy(f[:2], ufwDecode(fh[:2]))
			editUFWEntry(b, 0, func(r []byte) { le.PutUint16(r[4:], UFWCRC(f)) })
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

	for _, n := range []int{0, 63, 64, 623, 1024, len(fixture) - 1} {
		if _, err := parseUFW(fixture[:n]); err == nil {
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

			img, err := Read(path)
			if err != nil {
				t.Fatal(err)
			}

			if img.Target != SI || SIVersion(img) != tc.want {
				t.Fatal("wrong SI target or version")
			}

			checkUFWRebuild(t, img.Data)

			// Check the entry CRC independently of the container allowlist.
			b := bytes.Clone(img.Data)
			row := ufwDecode(b[ufwHeaderSize+2*ufwEntrySize : ufwHeaderSize+3*ufwEntrySize])
			b[le.Uint32(row[8:])] ^= 1

			if _, err := parseUFW(b); err == nil || !strings.Contains(err.Error(), "isd_config.ini CRC") {
				t.Fatalf("expected isd_config.ini CRC failure, got %v", err)
			}
		})
	}
}
