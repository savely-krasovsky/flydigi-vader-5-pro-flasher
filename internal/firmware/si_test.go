package firmware

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func editUFWEntry(b []byte, i int, edit func([]byte)) {
	off := ufwHeaderSize + i*ufwEntrySize
	row := ufwDecode(b[off : off+ufwEntrySize])
	edit(row)
	copy(b[off:], ufwDecode(row))
	sealUFWHeader(b, ufwDecode(b[:ufwHeaderSize]))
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

	return buildUFW(ufwParts{
		flash, nil, []byte("test config"), make([]byte, 65), []byte("test script"), make([]byte, 144), tail,
	})
}

func checkUFWRebuild(t *testing.T, b []byte) {
	t.Helper()

	parts, err := parseUFW(b)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(buildUFW(*parts), b) {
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

func TestSIComponentsRequireFactoryImage(t *testing.T) {
	for _, img := range []*Image{nil, {Target: RF}, {Target: SI, Data: ufwFixture()}} {
		if _, err := SIComponents(img); err == nil {
			t.Fatal("accepted unverified SI template")
		}
	}

	if _, err := packSI(make([]byte, 217948), nil); err == nil {
		t.Fatal("accepted an unknown application of the right size")
	}
}

// Exercise both SDFILE layouts on CI without distributing a factory image.
func TestSIFlashLayout(t *testing.T) {
	boot := bytes.Repeat([]byte{0x11}, 0x3000)
	cfg := bytes.Repeat([]byte{0x22}, 880)

	for _, size := range []int{217756, 217948} {
		app := bytes.Repeat([]byte{0x33}, size)
		flash := buildSIFlash(boot, app, cfg)
		end := len(boot) + 192 + size + len(cfg)

		if len(flash) != SIFlashSize || !bytes.HasPrefix(flash, boot) ||
			!bytes.Equal(flash[end:], bytes.Repeat([]byte{0xff}, SIFlashSize-end)) {
			t.Fatalf("app size %d: wrong boot or padding", size)
		}

		area := UFWRegion(flash[len(boot):end], 0x5f0f, 0)
		for off := 0; off < 192; off += 32 {
			if le.Uint16(area[off:]) != UFWCRC(area[off+2:off+32]) {
				t.Fatalf("app size %d: bad directory record at %d", size, off)
			}
		}

		if int(le.Uint32(area[8:])) != len(area) || le.Uint16(area[2:]) != UFWCRC(area[32:]) ||
			le.Uint32(area[36:]) != 192 || int(le.Uint32(area[40:])) != size ||
			int(le.Uint32(area[68:])) != 192+size || int(le.Uint32(area[72:])) != len(cfg) ||
			!bytes.Equal(area[192:192+size], app) || !bytes.Equal(area[192+size:], cfg) {
			t.Fatalf("app size %d: incorrect SDFILE layout", size)
		}
	}
}

func checkAppRebuild(t *testing.T, img *Image) {
	t.Helper()

	files, err := SIComponents(img)
	if err != nil {
		t.Fatal(err)
	}

	parts, err := parseUFW(img.Data)
	if err != nil {
		t.Fatal(err)
	}

	area := UFWRegion(parts[0][siBootSize:SIFlashSize-16], 0x5f0f, 0)
	app := area[siDirSize : siDirSize+le.Uint32(area[40:])]

	if path := os.Getenv("VADER5_SI_APP_3605"); path != "" && SIVersion(img) == 0x3605 {
		app, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		t.Logf("rebuilding from %s", path)
	}

	got, err := packSI(app, files)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(img.Data, got.Data) {
		t.Fatal("rebuilt application and vendor components differ from the original UFW")
	}

	bad := bytes.Clone(app)
	bad[0] ^= 1

	if _, err := packSI(bad, files); err == nil {
		t.Fatal("accepted a changed application")
	}

	for name, body := range files {
		changed := bytes.Clone(body)
		changed[0] ^= 1
		files[name] = changed

		if _, err := packSI(app, files); err == nil {
			t.Errorf("accepted a change to %s", name)
		}

		files[name] = body
	}

	delete(files, "tail.bin")

	if _, err := packSI(app, files); err == nil {
		t.Fatal("accepted missing tail")
	}
}

func TestFactorySI(t *testing.T) {
	for _, tc := range []struct {
		file string
		want uint16
	}{
		{"si_chip_V3518.ufw", 0x3518},
		{"si_chip_V3605.ufw", 0x3605},
	} {
		t.Run(tc.file, func(t *testing.T) {
			img, err := Read(testkit.Stock(t, tc.file))
			if err != nil {
				t.Fatal(err)
			}

			if img.Target != SI || SIVersion(img) != tc.want {
				t.Fatal("wrong SI target or version")
			}

			checkUFWRebuild(t, img.Data)
			checkAppRebuild(t, img)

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
