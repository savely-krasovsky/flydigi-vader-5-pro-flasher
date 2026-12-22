package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUSBParent(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	usb := filepath.Join(root, "usb1", "1-2")

	hidDevice := filepath.Join(usb, "1-2:1.2", "0003:37D7:2401.0001")
	if err := os.MkdirAll(hidDevice, 0o755); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(root, "device")
	if err := os.Symlink(hidDevice, link); err != nil {
		t.Fatal(err)
	}

	if _, err := usbParent(link); err == nil {
		t.Fatal("accepted a missing uevent")
	}

	for uevent, ok := range map[string]bool{
		"MAJOR=189\nDEVTYPE=usb_device\nDRIVER=usb\n": true,
		"DEVTYPE=usb_interface\n":                     false,
	} {
		if err := os.WriteFile(filepath.Join(usb, "uevent"), []byte(uevent), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := usbParent(link)
		if ok != (err == nil) || ok && got != usb {
			t.Errorf("%q: %q, %v", uevent, got, err)
		}
	}
}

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
