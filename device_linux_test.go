package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUSBIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := checkUSBIdentity(dir); err == nil {
		t.Fatal("accepted a missing USB identity")
	}

	for _, tc := range []struct {
		vid, pid string
		ok       bool
	}{
		{"37d7", "2401", true},
		{"37D7", "2401", true},
		{"0483", "5720", false},
		{"37d7", "2402", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, "idVendor"), []byte(tc.vid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, "idProduct"), []byte(tc.pid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := checkUSBIdentity(dir); (err == nil) != tc.ok {
			t.Errorf("%s:%s: %v", tc.vid, tc.pid, err)
		}
	}
}
