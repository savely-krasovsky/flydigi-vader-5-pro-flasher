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
