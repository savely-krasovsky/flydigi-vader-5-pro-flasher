package firmware

import (
	"bytes"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func customFixture(t *testing.T) (stock *Image, files map[string][]byte, app []byte) {
	t.Helper()

	stock, err := Read(testkit.Stock(t, "si_chip_V3605.ufw"))
	if err != nil {
		t.Fatal(err)
	}

	files, err = SIComponents(stock)
	if err != nil {
		t.Fatal(err)
	}

	app = make([]byte, 207740)
	for i := range app {
		app[i] = byte(i*7 + i>>9)
	}

	return stock, files, app
}

func TestPackSICustom(t *testing.T) {
	stock, files, app := customFixture(t)

	img, err := packSICustom(app, files)
	if err != nil {
		t.Fatal(err)
	}

	if img.Target != SI || SIVersion(img) != 0 {
		t.Fatal("a custom image must not pass for a factory one")
	}

	if _, err = Parse(img.Data); err == nil {
		t.Fatal("the ordinary reader took a custom SI image")
	}

	if _, err = SIPayload(img); err == nil {
		t.Fatal("the factory payload was made from a custom SI image")
	}

	read, err := parseSICustom(img.Data, stock)
	if err != nil {
		t.Fatal(err)
	}

	payload, err := SICustomPayload(read, stock)
	if err != nil {
		t.Fatal(err)
	}

	want, err := SIPayload(stock)
	if err != nil {
		t.Fatal(err)
	}

	if len(payload) != SIFlashSize || !bytes.Equal(payload[:siBootSize], want[:siBootSize]) ||
		!bytes.Equal(payload[SIFlashSize-16:], want[SIFlashSize-16:]) {
		t.Fatal("the boot code or the marker is not the factory's")
	}

	a, r := siArea(payload), siArea(want)
	padded := bytes.Repeat([]byte{0xff}, siCustomAppSize)
	copy(padded, app)

	if !bytes.Equal(a[siDirSize:siCustomCfg], padded) {
		t.Fatal("the application is not where the factory one is")
	}

	if !bytes.Equal(a[siCustomCfg:], r[siCustomCfg:]) || !bytes.Equal(a[36:siDirSize], r[36:siDirSize]) ||
		!bytes.Equal(a[4:32], r[4:32]) {
		t.Fatal("the directory or cfg_tool.bin differs from the factory's")
	}
}

func TestPackSICustomRefusals(t *testing.T) {
	stock, files, app := customFixture(t)

	for name, bad := range map[string][]byte{
		"empty":    nil,
		"too long": make([]byte, siCustomAppSize+1),
		"factory":  siArea(mustParts(t, stock)[0])[siDirSize:siCustomCfg],
	} {
		if _, err := packSICustom(bad, files); err == nil {
			t.Fatal("packed an application that is", name)
		}
	}

	if _, err := packSICustom(app, map[string][]byte{}); err == nil {
		t.Fatal("packed without the vendor components")
	}

	if _, err := packSICustom(make([]byte, siCustomAppSize), files); err != nil {
		t.Fatal("an application of the factory length was refused:", err)
	}
}

func mustParts(t *testing.T, img *Image) *ufwParts {
	t.Helper()

	parts, err := parseUFW(img.Data)
	if err != nil {
		t.Fatal(err)
	}

	return parts
}

func TestReadSICustomRefusals(t *testing.T) {
	stock, files, app := customFixture(t)

	img, err := packSICustom(app, files)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = parseSICustom(stock.Data, stock); err == nil || !strings.Contains(err.Error(), "not a custom") {
		t.Fatal("the factory image passed for a custom one:", err)
	}

	old, err := Read(testkit.Stock(t, "si_chip_V3518.ufw"))
	if err != nil {
		t.Fatal(err)
	}

	for _, reference := range []*Image{nil, old, img} {
		if _, err = parseSICustom(img.Data, reference); err == nil {
			t.Fatal("a reference other than factory 3.6.0.5 was taken")
		}
	}

	// A byte changed anywhere breaks a checksum of the container.
	for _, at := range []int{0, ufwHeaderSize + 3, ufwDataOffset + 0x1000, ufwDataOffset + 0x20000, len(img.Data) - 1} {
		bad := bytes.Clone(img.Data)
		bad[at] ^= 1

		if _, err = parseSICustom(bad, stock); err == nil {
			t.Fatalf("a change at %#x was accepted", at)
		}
	}

	// Resealed changes outside the application are refused too.
	for name, change := range map[string]func(map[string][]byte){
		"cfg_tool.bin": func(f map[string][]byte) { f["cfg_tool.bin"][10] ^= 1 },
		"boot.bin":     func(f map[string][]byte) { f["3605-boot.bin"][0x2000] ^= 1 },
		"ota.bin":      func(f map[string][]byte) { f["ota.bin"][5] ^= 1 },
	} {
		altered := make(map[string][]byte, len(files))
		for k, v := range files {
			altered[k] = bytes.Clone(v)
		}

		change(altered)

		other, err := packSICustom(app, altered)
		if err != nil {
			t.Fatal(name, err)
		}

		if _, err = parseSICustom(other.Data, stock); err == nil {
			t.Fatal("accepted a custom image with another", name)
		}
	}
}
