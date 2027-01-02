package firmware

import (
	"bytes"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func factoryFlash(t *testing.T, name string) []byte {
	t.Helper()

	img, err := Read(testkit.Stock(t, name))
	if err != nil {
		t.Fatal(err)
	}

	flash, err := SIPayload(img)
	if err != nil {
		t.Fatal(err)
	}

	return flash
}

func TestSICustomFlash(t *testing.T) {
	stock := factoryFlash(t, "si_chip_V3605.ufw")

	if !SIFactoryContainer(stock) || SIFactoryContainer(factoryFlash(t, "si_chip_V3518.ufw")) {
		t.Fatal("only the 3.6.0.5 flash is its container")
	}

	app := testkit.SIApplication(3000)

	custom, err := SICustomFlash(stock, app)
	if err != nil {
		t.Fatal(err)
	}

	area := siArea(custom)
	if !bytes.Equal(area[siDirSize:siDirSize+len(app)], app) || area[siDirSize+len(app)] != 0xff ||
		!SIFactoryContainer(custom) || bytes.Equal(custom, stock) {
		t.Fatal("the application is not in place")
	}

	for i, b := range siArea(stock) {
		if b != area[i] && !siApplicationByte(i) {
			t.Fatalf("byte %#x outside the application changed", i)
		}
	}

	if !bytes.Equal(custom[:siBootSize], stock[:siBootSize]) ||
		!bytes.Equal(custom[SIFlashSize-16:], stock[SIFlashSize-16:]) {
		t.Fatal("the boot code or the marker changed")
	}

	// Another application goes over a custom one, and a changed application
	// without its checksums is still a container.
	again, err := SICustomFlash(custom, testkit.SIApplication(40))
	if err != nil || bytes.Equal(again, custom) {
		t.Fatal("custom over custom:", err)
	}

	broken := bytes.Clone(custom)
	broken[siBootSize+siDirSize+64] ^= 0xff

	if !SIFactoryContainer(broken) {
		t.Fatal("a damaged application hides the container")
	}

	for _, off := range []int{0, siBootSize + 8, siBootSize + siCustomCfg, SIFlashSize - 1} {
		other := bytes.Clone(stock)
		other[off] ^= 1

		if SIFactoryContainer(other) {
			t.Fatalf("a change at %#x outside the application passed", off)
		}

		if _, err := SICustomFlash(other, app); err == nil {
			t.Fatalf("a flash changed at %#x took an application", off)
		}
	}
}

func TestCheckSIApplication(t *testing.T) {
	stock := factoryFlash(t, "si_chip_V3605.ufw")

	main, err := Read(testkit.Stock(t, "main_chip_V7228.bin"))
	if err != nil {
		t.Fatal(err)
	}

	for name, app := range map[string][]byte{
		"empty":    nil,
		"text":     bytes.Repeat([]byte("readme "), 100),
		"too long": testkit.SIApplication(siCustomAppSize + 1),
		"factory":  siArea(stock)[siDirSize:siCustomCfg],
		"main":     main.Data,
	} {
		if CheckSIApplication(app) == nil {
			t.Error(name, "was accepted")
		}
	}

	if err := CheckSIApplication(testkit.SIApplication(siCustomAppSize)); err != nil {
		t.Fatal(err)
	}
}
