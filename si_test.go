package main

import (
	"bytes"
	"encoding/hex"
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

func siFixtureImage(t *testing.T, want uint16) *image {
	t.Helper()

	for h, v := range factorySI {
		if v == want {
			b, err := hex.DecodeString(h)
			if err != nil {
				t.Fatal(err)
			}

			return &image{target: siChip, digest: [32]byte(b)}
		}
	}

	t.Fatal("missing factory SI version")

	return nil
}

func TestSITransition(t *testing.T) {
	for _, tc := range []struct {
		main, old, next uint16
		ok              bool
	}{
		{0x7154, 0x3517, 0x3605, false},
		{0x7154, 0x3518, 0x3605, true},
		{0x7154, 0x3605, 0x3605, false},
		{0x7228, 0x3605, 0x3605, false},
		{0x7228, 0x3517, 0x3605, false},
		{0x7154, 0, 0x3605, false},
		{0x7154, 0x3606, 0x3605, false},
		{0x7154, 0x3605, 0x3518, true},
		{0x7228, 0x3605, 0x3518, false},
		{0x7154, 0x3518, 0x3518, false},
	} {
		err := checkSITransition(identity{main: tc.main, si: tc.old, version: 0x1048}, siFixtureImage(t, tc.next))
		if (err == nil) != tc.ok {
			t.Errorf("%04x / %04x -> %04x: %v", tc.main, tc.old, tc.next, err)
		}
	}
}

func TestSIDryRunAndGenericWriteRefused(t *testing.T) {
	img := siFixtureImage(t, 0x3605)

	u := updater{} // Real write must fail even before discovering a device.
	if err := u.run(t.Context(), img, true); err == nil {
		t.Fatal("SI write enabled")
	}

	s, cfg, ota := probeFixture(rf, 0x7154, 0x1048, 1)
	h := cfg.replies[1]
	h[20], h[21] = 0x35, 0x18
	h[32] = sum(h[3:32])
	s.close = func() {}

	var log bytes.Buffer

	u = updater{
		discover: func() (attachment, error) { return s.attachment, nil },
		open:     func(attachment) (*session, error) { return s, nil },
		out:      &log,
	}
	if err := u.run(t.Context(), img, false); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(log.String(), "no update mode entered") || len(cfg.writes) != 2 || len(ota.writes) != 1 {
		t.Fatalf("dry run wrote more than identity queries: %s", log.String())
	}

	u.discover = func() (attachment, error) { return attachment{kind: dongle}, nil }
	if err := u.run(t.Context(), img, false); err == nil {
		t.Fatal("receiver accepted for SI")
	}
}

func TestSICompatibleDryRun(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		main, rfVersion, old, next uint16
		opt, ok                    bool
	}{
		{"same explicit", 0x7154, 0x1048, 0x3605, 0x3605, true, true},
		{"same implicit", 0x7154, 0x1048, 0x3605, 0x3605, false, false},
		{"downgrade explicit", 0x7154, 0x1048, 0x3605, 0x3518, true, true},
		{"upgrade normal", 0x7154, 0x1048, 0x3518, 0x3605, false, true},
		{"upgrade incompatible flag", 0x7154, 0x1048, 0x3518, 0x3605, true, false},
		{"modern main unvalidated", 0x7228, 0x1048, 0x3605, 0x3605, true, false},
		{"old RF refused", 0x7154, 0x1024, 0x3605, 0x3605, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := byte(1)
			if tc.main == 0x7228 {
				mode = 0
			}

			s, cfg, ota := probeFixture(rf, tc.main, tc.rfVersion, mode)
			h := cfg.replies[1]
			h[20], h[21] = byte(tc.old>>8), byte(tc.old)
			h[32] = sum(h[3:32])
			s.close = func() {}

			var log bytes.Buffer

			u := updater{discover: func() (attachment, error) { return s.attachment, nil }, open: func(attachment) (*session, error) { return s, nil }, out: &log, siCompatibleLightingSource: tc.opt, prepareLoader: func(attachment) (loaderWaiter, error) { t.Fatal("dry-run tried loader"); return nil, nil }, confirm: func(*image) error { t.Fatal("dry-run tried confirmation"); return nil }}

			e := u.run(t.Context(), siFixtureImage(t, tc.next), false)
			if (e == nil) != tc.ok || len(cfg.writes) != 2 || len(ota.writes) != 1 {
				t.Fatalf("err=%v config=%d ota=%d log=%s", e, len(cfg.writes), len(ota.writes), log.String())
			}

			if tc.opt && tc.ok && !strings.Contains(log.String(), "physical payload compatibility NOT checked in dry-run") {
				t.Fatal("missing limitation")
			}
		})
	}

	img := siFixtureImage(t, 0x3605)
	if e := runConnected(t.Context(), options{cmd: "flash", dry: true, compatibleLightingSource: true}, img); e == nil || !strings.Contains(e.Error(), "reference") {
		t.Fatal("missing exact source reference not refused before discovery", e)
	}
}
