package si

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

// testApp is a custom application of the tests.
var testApp = testkit.SIApplication(16384)

// mockFlash is a whole flash with payload in front and made-up settings
// behind it.
func mockFlash(payload []byte) []byte {
	full := bytes.Repeat([]byte{0xff}, physicalFlashSize)
	copy(full, payload)

	for i := firmware.SIFlashSize; i < len(full); i += 83 {
		full[i] = byte(i % 251)
	}

	return full
}

func factoryTarget(t *testing.T, name string) *target {
	t.Helper()

	tg, err := readTarget(testkit.Stock(t, name))
	if err != nil {
		t.Fatal(err)
	}

	return tg
}

func customTarget(t *testing.T, app []byte) *target {
	t.Helper()

	path := filepath.Join(t.TempDir(), "si.bin")
	if err := os.WriteFile(path, app, 0o600); err != nil {
		t.Fatal(err)
	}

	tg, err := readTarget(path)
	if err != nil {
		t.Fatal(err)
	}

	return tg
}

// flashes are the contents a chip can hold in the tests.
func flashes(t *testing.T) map[string][]byte {
	t.Helper()

	f3518, f3605 := factoryTarget(t, "si_chip_V3518.ufw").payload, factoryTarget(t, "si_chip_V3605.ufw").payload

	custom, err := firmware.SICustomFlash(f3605, testApp)
	if err != nil {
		t.Fatal(err)
	}

	// An application changed in place, as a tool that patches colors leaves
	// it, and one whose checksum was not even updated.
	damaged := bytes.Clone(custom)
	damaged[0x8000] ^= 0xff

	unknown := bytes.Clone(f3605)
	unknown[0x100] ^= 1

	marker := bytes.Clone(f3518)
	marker[firmware.SIFlashSize-1] ^= 1

	return map[string][]byte{
		"3518": mockFlash(f3518), "3605": mockFlash(f3605), "custom": mockFlash(custom),
		"damaged": mockFlash(damaged), "unknown": mockFlash(unknown), "marker": mockFlash(marker),
	}
}

func TestReadTarget(t *testing.T) {
	if tg := factoryTarget(t, "si_chip_V3605.ufw"); tg.version != firmware.SI3605 || tg.app != nil ||
		len(tg.payload) != firmware.SIFlashSize || tg.name() != "factory SI 3.6.0.5" {
		t.Fatalf("factory target %+v", tg.version)
	}

	if tg := customTarget(t, testApp); tg.version != 0 || !bytes.Equal(tg.app, testApp) || tg.image.Target != firmware.SI {
		t.Fatal("custom target")
	}

	for _, name := range []string{"main_chip_V7228.bin", "rf_chip_V1048.bin"} {
		if _, err := readTarget(testkit.Stock(t, name)); err == nil {
			t.Fatal(name, "was taken as an SI image")
		}
	}

	if _, err := readTarget(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing file was read")
	}

	img, err := firmware.Read(testkit.Stock(t, "si_chip_V3518.ufw"))
	if err != nil || CheckImage(img) != nil {
		t.Fatal(err)
	}
}

func TestPayloadFor(t *testing.T) {
	all := flashes(t)
	targets := map[string]*target{
		"3518": factoryTarget(t, "si_chip_V3518.ufw"), "3605": factoryTarget(t, "si_chip_V3605.ufw"),
		"custom": customTarget(t, testApp), "other": customTarget(t, testkit.SIApplication(64)),
	}

	const (
		write = iota
		same
		refuse
	)

	for _, tc := range []struct {
		flash, target string
		want          int
	}{
		{"3518", "3605", write}, {"3605", "3518", write},
		{"3518", "3518", same}, {"3605", "3605", same},
		{"3605", "custom", write}, {"custom", "custom", same}, {"custom", "other", write},
		{"custom", "3605", write}, {"custom", "3518", write},
		{"damaged", "3605", write}, {"damaged", "3518", write}, {"damaged", "custom", write},
		{"3518", "custom", refuse}, {"marker", "custom", refuse}, {"unknown", "custom", refuse},
		{"unknown", "3605", refuse}, {"unknown", "3518", refuse}, {"marker", "3605", refuse}, {"marker", "3518", refuse},
	} {
		before := all[tc.flash]
		payload, err := targets[tc.target].payloadFor(before)

		switch tc.want {
		case write:
			if err != nil || len(payload) != firmware.SIFlashSize || bytes.Equal(payload, before[:firmware.SIFlashSize]) {
				t.Errorf("%s over %s: %v", tc.target, tc.flash, err)
			}

			if targets[tc.target].app == nil && !bytes.Equal(payload, targets[tc.target].payload) {
				t.Errorf("%s over %s: not the factory payload", tc.target, tc.flash)
			}
		case same:
			if !errors.Is(err, errAlreadyFactory) {
				t.Errorf("%s over %s: %v, want nothing to write", tc.target, tc.flash, err)
			}
		case refuse:
			if err == nil || nothingToWrite(err) {
				t.Errorf("%s over %s was not refused: %v", tc.target, tc.flash, err)
			}
		}
	}

	if _, err := targets["3605"].payloadFor(all["3518"][:firmware.SIFlashSize]); err == nil {
		t.Fatal("a partial flash was accepted")
	}

	// What a written custom application leaves is what a second look expects.
	want, err := expectedWritten(targets["custom"], all["3605"])
	if err != nil || !bytes.Equal(want, all["custom"]) {
		t.Fatal("expected flash after a custom write:", err)
	}

	if _, err = expectedWritten(targets["custom"], all["3518"]); err == nil {
		t.Fatal("a backup the image does not go over was accepted")
	}
}

func TestDescribeFlash(t *testing.T) {
	for name, want := range map[string]string{
		"3518": "factory SI 3.5.1.8", "3605": "factory SI 3.6.0.5",
		"custom": "factory SI 3.6.0.5 with another application", "unknown": "an unknown image",
	} {
		if got := describeFlash(flashes(t)[name][:firmware.SIFlashSize]); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
