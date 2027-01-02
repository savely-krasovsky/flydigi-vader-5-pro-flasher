package update

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

// The image tells its chip. A target only has to agree, and what is no image
// is refused before a device is looked for.
func TestReadImage(t *testing.T) {
	app := filepath.Join(t.TempDir(), "si.bin")
	if err := os.WriteFile(app, testkit.SIApplication(200000), 0o600); err != nil {
		t.Fatal(err)
	}

	main, ufw := testkit.Stock(t, "main_chip_V7228.bin"), testkit.Stock(t, "si_chip_V3605.ufw")

	readme := filepath.Join(t.TempDir(), "readme.txt")
	if err := os.WriteFile(readme, bytes.Repeat([]byte("text "), 1000), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		target firmware.Target
		path   string
		want   firmware.Target
	}{
		{"", main, firmware.Main}, {firmware.Main, main, firmware.Main},
		{"", ufw, firmware.SI}, {firmware.SI, ufw, firmware.SI},
		{"", app, firmware.SI}, {firmware.SI, app, firmware.SI},
		{"", readme, ""}, {firmware.SI, readme, ""},
		{firmware.RF, main, ""}, {firmware.SI, main, ""}, {firmware.Main, ufw, ""}, {firmware.Main, app, ""},
	} {
		img, err := ReadImage(tc.path, tc.target)
		if (err == nil) != (tc.want != "") || (err == nil && img.Target != tc.want) {
			t.Errorf("%q %s: %v", tc.target, filepath.Base(tc.path), err)
		}
	}
}

func TestFlashRefusesABackupOfAnotherChip(t *testing.T) {
	img := &firmware.Image{Target: firmware.Main}
	if err := Flash(t.Context(), img, Options{DryRun: true, Backup: "b.bin"}); err == nil {
		t.Fatal("a backup was accepted for Main")
	}
}
