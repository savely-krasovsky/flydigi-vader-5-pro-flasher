package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const permissionHint = "run with sudo or add the udev rule from the README"

// checkUSBIdentity compares the USB device at the port with the HID interfaces.
func checkUSBIdentity(path string) error {
	vid, err := usbAttribute(path, "idVendor")
	if err != nil {
		return err
	}

	pid, err := usbAttribute(path, "idProduct")
	if err != nil {
		return err
	}

	wantVid := fmt.Sprintf("%04x", vendorID)
	wantPid := fmt.Sprintf("%04x", productID)

	if !strings.EqualFold(vid, wantVid) || !strings.EqualFold(pid, wantPid) {
		return fmt.Errorf("unexpected USB device %s:%s, expected %s:%s", vid, pid, wantVid, wantPid)
	}

	return nil
}

func processes() ([]string, error) {
	paths, err := filepath.Glob("/proc/[0-9]*/comm")
	if err != nil {
		return nil, err
	}

	var names []string

	for _, path := range paths {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
			continue // The process has exited.
		}

		if err != nil {
			return nil, err
		}

		names = append(names, strings.TrimSpace(string(b)))
	}

	return names, nil
}

func usbAttribute(location, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(location, name))
	return strings.TrimSpace(string(b)), err
}

func usbNumbers(location string) (id, devnum string, err error) {
	var v [3]string
	for i, name := range []string{"idVendor", "idProduct", "devnum"} {
		if v[i], err = usbAttribute(location, name); err != nil {
			return "", "", err
		}
	}

	return v[0] + ":" + v[1], v[2], nil
}
