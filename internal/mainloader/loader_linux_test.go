package mainloader

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestUSBControlLayout(t *testing.T) {
	var c usbControl
	// struct usbdevfs_ctrltransfer on 64-bit systems.
	if unsafe.Sizeof(c) != 24 || unsafe.Offsetof(c.timeout) != 8 || unsafe.Offsetof(c.data) != 16 {
		t.Fatalf("size %d, timeout at %d, data at %d", unsafe.Sizeof(c), unsafe.Offsetof(c.timeout), unsafe.Offsetof(c.data))
	}
}

func TestUSBNumbers(t *testing.T) {
	location := t.TempDir()
	for name, value := range map[string]string{"idVendor": "0483\n", "idProduct": "5720\n", "devnum": "16\n"} {
		if err := os.WriteFile(filepath.Join(location, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	n := usbNode{devnum: "16"}
	if !n.current(location, loaderUSB) || n.current(location, normalUSB) {
		t.Fatal("wrong USB ID")
	}

	if _, err := openUSB(location, normalUSB); err == nil {
		t.Fatal("opened the wrong device")
	}

	n.devnum = "15"
	if n.current(location, loaderUSB) {
		t.Fatal("accepted an old device number")
	}
}
