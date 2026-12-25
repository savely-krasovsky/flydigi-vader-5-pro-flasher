package main

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func siTestAttr(t *testing.T, path, name, value string) {
	t.Helper()

	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(path, name), []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func siTestSG(t *testing.T, root, port, sg string) string {
	t.Helper()

	p := filepath.Join(port, "1-1:1.0", "host0", "target0:0:0", "0:0:0:0")
	siTestAttr(t, p, "vendor", "BR23")
	siTestAttr(t, p, "model", "UBOOT1.00")
	siTestAttr(t, filepath.Join(root, sg), "dev", "21:0")

	if err := os.Symlink(p, filepath.Join(root, sg, "device")); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestFindSISG(t *testing.T) {
	root := t.TempDir()
	port := filepath.Join(root, "usb", "1-1")
	sgRoot := filepath.Join(root, "scsi_generic")

	siTestAttr(t, port, "idVendor", "4c4a")
	siTestAttr(t, port, "idProduct", "2342")
	siTestAttr(t, port, "devnum", "12")
	siTestAttr(t, port, "uevent", "DEVTYPE=usb_device")
	p := siTestSG(t, sgRoot, port, "sg0")

	got, err := findSISG(port, sgRoot)
	if err != nil || got.name != "sg0" || got.devnum != "12" || got.dev != "21:0" {
		t.Fatalf("unexpected SCSI node: %+v %v", got, err)
	}

	other := filepath.Join(root, "usb", "1-2")
	siTestAttr(t, other, "idVendor", "4c4a")
	siTestAttr(t, other, "idProduct", "2342")
	siTestAttr(t, other, "devnum", "13")
	siTestAttr(t, other, "uevent", "DEVTYPE=usb_device")

	if _, err := findSISG(other, sgRoot); err == nil {
		t.Fatal("selected SCSI node from another port")
	}

	siTestAttr(t, port, "idProduct", "2401")

	if _, err := findSISG(port, sgRoot); err == nil {
		t.Fatal("wrong USB identity accepted")
	}

	siTestAttr(t, port, "idProduct", "2342")
	siTestAttr(t, p, "model", "OTHER")

	if _, err := findSISG(port, sgRoot); err == nil {
		t.Fatal("wrong SCSI model accepted")
	}

	siTestAttr(t, p, "model", "UBOOT1.00")
	siTestSG(t, sgRoot, port, "sg1")

	if _, err := findSISG(port, sgRoot); err == nil {
		t.Fatal("ambiguous SCSI nodes accepted")
	}
}

func TestSIInquiry(t *testing.T) {
	b := make([]byte, 36)
	copy(b[8:16], "BR23    ")
	copy(b[16:32], "UBOOT1.00       ")

	if err := checkSIInquiry(b, siSGIOHeader{}); err != nil {
		t.Fatal(err)
	}

	for _, h := range []siSGIOHeader{
		{status: 2}, {hostStatus: 1}, {driverStatus: 8}, {info: 1}, {residual: 1}, {residual: -1},
	} {
		if err := checkSIInquiry(b, h); err == nil {
			t.Fatal("failed SCSI result accepted")
		}
	}

	if err := checkSIInquiry(b[:35], siSGIOHeader{}); err == nil {
		t.Fatal("short inquiry accepted")
	}

	b[8] = 'X'
	if err := checkSIInquiry(b, siSGIOHeader{}); err == nil {
		t.Fatal("wrong inquiry vendor accepted")
	}

	// Linux sg_io_hdr_t ABI on its 32- and 64-bit architectures.
	want := uintptr(64)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 88
	}

	if unsafe.Sizeof(siSGIOHeader{}) != want {
		t.Fatal("incorrect SG_IO structure layout")
	}
}

func TestSIInquiryReadDirection(t *testing.T) {
	data := make([]byte, 36)
	sense := make([]byte, 64)
	cmd := [6]byte{0x12, 0, 0, 0, 36, 0}
	h := newSIInquiryHeader(data, sense, &cmd)
	// Linux SG_DXFER_FROM_DEV == -3; -2 means data OUT and can reset the loader.
	if h.direction != -3 || h.interfaceID != 'S' || h.transferLen != 36 || h.cmdLen != 6 ||
		h.maxSense != 64 || h.data != unsafe.Pointer(&data[0]) || h.command != unsafe.Pointer(&cmd[0]) {
		t.Fatalf("incorrect INQUIRY transfer header: %+v", h)
	}
}
