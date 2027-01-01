package main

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

	o := options{cmd: "pack-si", source: filepath.Join(dir, "bad.ufw"), path: "app.bin", output: filepath.Join(dir, "out.ufw")}
	if err := os.WriteFile(o.source, []byte("bad template"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := execute(t.Context(), o); err == nil {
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

	o := options{cmd: "pack-si", source: template, path: app, output: filepath.Join(t.TempDir(), "out.ufw")}
	if err := execute(t.Context(), o); err != nil {
		t.Fatal(err)
	}

	if err := execute(t.Context(), o); !errors.Is(err, os.ErrExist) {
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

func TestPackSICustomFile(t *testing.T) {
	stock, dir := testkit.Stock(t, "si_chip_V3605.ufw"), t.TempDir()

	app := filepath.Join(dir, "si.bin")
	if err := os.WriteFile(app, bytes.Repeat([]byte{0x21, 0x43}, 100000), 0o600); err != nil {
		t.Fatal(err)
	}

	o := options{cmd: "pack-si", source: stock, path: app, output: filepath.Join(dir, "out.ufw")}
	if err := execute(t.Context(), o); err == nil {
		t.Fatal("a custom application was packed without --custom")
	}

	o.custom = true
	if err := execute(t.Context(), o); err != nil {
		t.Fatal(err)
	}

	// Neither verify nor flash reads what only flash-si-open --custom may write.
	for _, cmd := range []string{"verify", "flash"} {
		if err := execute(t.Context(), options{cmd: cmd, path: o.output, dry: true}); err == nil {
			t.Fatal(cmd, "took a custom SI image")
		}
	}
}
