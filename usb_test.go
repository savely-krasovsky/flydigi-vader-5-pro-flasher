package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The remaining tests call the real system APIs but never open a device.
func TestProcesses(t *testing.T) {
	names, err := processes()
	if err != nil {
		t.Fatal(err)
	}
	// Linux and macOS truncate long names to 15 or 16 bytes.
	self := filepath.Base(os.Args[0])
	if !slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.HasPrefix(self, n) }) {
		t.Fatalf("%s not found in %q", self, names)
	}
}

func TestLock(t *testing.T) {
	release, err := lockDevice()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := lockDevice(); err == nil {
		t.Fatal("second session accepted")
	}

	release()

	release, err = lockDevice()
	if err != nil {
		t.Fatal(err)
	}

	release()
}
