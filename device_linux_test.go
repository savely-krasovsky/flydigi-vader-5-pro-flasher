package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/telesma-app/hid"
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

func TestEnrichHIDInfo(t *testing.T) {
	root := t.TempDir()
	old := hidrawClassDir
	hidrawClassDir = filepath.Join(root, "hidraw")

	t.Cleanup(func() { hidrawClassDir = old })

	descDir := filepath.Join(hidrawClassDir, "hidraw7", "device")
	if err := os.MkdirAll(descDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// The dependency reports Usage 1 for this descriptor; the first usage is 0.
	desc := append([]byte{0x06, 0xef, 0xff, 0x09, 0x00, 0xa1, 0x01, 0x85, 0x05}, otaDescriptor(rf)[9:]...)
	if err := os.WriteFile(filepath.Join(descDir, "report_descriptor"), desc, 0o644); err != nil {
		t.Fatal(err)
	}

	h := hid.DeviceInfo{Path: "/dev/hidraw7", UsagePage: 0xffef, Usage: 1}
	if err := enrichHIDInfo(&h); err != nil {
		t.Fatal(err)
	}

	if h.UsagePage != 0xffef || h.Usage != 0 {
		t.Fatalf("got page %#04x usage %#04x", h.UsagePage, h.Usage)
	}

	if err := enrichHIDInfo(&hid.DeviceInfo{Path: "/dev/hidraw8"}); err == nil {
		t.Fatal("accepted a missing report descriptor")
	}
}
