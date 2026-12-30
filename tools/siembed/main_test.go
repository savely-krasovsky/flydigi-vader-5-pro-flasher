package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareRejectsBadInput(t *testing.T) {
	root := t.TempDir()

	bad := filepath.Join(root, "bad.ufw")
	if err := os.WriteFile(bad, []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(root, "siassets")
	if prepare(out, nil) == nil || prepare(out, []string{bad}) == nil {
		t.Fatal("accepted missing or invalid template")
	}

	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created outputs for invalid inputs")
	}
}

func TestInstallKeepsExistingFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ota.bin")
	for range 2 {
		if err := install(path, []byte("same")); err != nil {
			t.Fatal(err)
		}
	}

	if install(path, []byte("other")) == nil {
		t.Fatal("accepted conflicting component")
	}

	b, err := os.ReadFile(path)
	if err != nil || string(b) != "same" {
		t.Fatal("changed existing file", err)
	}
}

func TestPrepareBothVersions(t *testing.T) {
	old, current := os.Getenv("VADER5_SI_3518"), os.Getenv("VADER5_SI_3605")
	if old == "" || current == "" {
		t.Skip("requires both stock UFWs")
	}

	dir := t.TempDir()
	if err := prepare(dir, []string{old, current}); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 10 {
		t.Fatal("wrong component count", len(entries), err)
	}

	for _, entry := range entries {
		switch entry.Name() {
		case "ota.bin", "cfg_tool.bin", "script.ver", "tail.bin",
			"3518-boot.bin", "3518-isd_config.ini", "3518-blimit.bin",
			"3605-boot.bin", "3605-isd_config.ini", "3605-blimit.bin":
		default:
			t.Fatal("unexpected embedded component", entry.Name())
		}
	}
}
