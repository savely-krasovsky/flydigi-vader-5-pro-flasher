package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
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
	stock, app := os.Getenv("VADER5_SI_3605"), os.Getenv("VADER5_SI_APP_3605")
	if stock == "" || app == "" {
		t.Skip("requires stock 3605 UFW and the tagged application")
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
