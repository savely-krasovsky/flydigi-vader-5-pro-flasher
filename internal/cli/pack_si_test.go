package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestPackSIRejectsInvalidTemplate(t *testing.T) {
	dir := t.TempDir()

	o := struct{ source, path, output string }{filepath.Join(dir, "bad.ufw"), "app.bin", filepath.Join(dir, "out.ufw")}
	if err := os.WriteFile(o.source, []byte("bad template"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := packSI(o.path, o.output, o.source, nil); err == nil {
		t.Fatal("invalid template accepted")
	}

	if _, err := os.Stat(o.output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected output", err)
	}
}

func TestPackSIFile(t *testing.T) {
	stock, app := testkit.Stock(t, "si_chip_V3605.ufw"), os.Getenv("VADER5_SI_APP_3605")
	if app == "" {
		t.Skip("requires the tagged application")
	}

	checkPackSIFile(t, app, stock, stock)
}

func checkPackSIFile(t *testing.T, app, template, stock string) {
	t.Helper()

	want, err := os.ReadFile(stock)
	if err != nil {
		t.Fatal(err)
	}

	o := struct{ source, path, output string }{template, app, filepath.Join(t.TempDir(), "out.ufw")}
	if err := packSI(o.path, o.output, o.source, nil); err != nil {
		t.Fatal(err)
	}

	if err := packSI(o.path, o.output, o.source, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal("expected refusal to overwrite the UFW", err)
	}

	got, err := os.ReadFile(o.output)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Fatal("repacked UFW differs from the original")
	}
}

func TestPackSIRefusesACustomApplication(t *testing.T) {
	stock, dir := testkit.Stock(t, "si_chip_V3605.ufw"), t.TempDir()

	app := filepath.Join(dir, "si.bin")
	if err := os.WriteFile(app, testkit.SIApplication(200000), 0o600); err != nil {
		t.Fatal(err)
	}

	o := struct{ source, path, output string }{stock, app, filepath.Join(dir, "out.ufw")}
	if err := packSI(o.path, o.output, o.source, nil); err == nil {
		t.Fatal("an application that is not a factory one was packed")
	}
}
