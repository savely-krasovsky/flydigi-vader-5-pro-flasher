package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/telesma-app/hid"
	"golang.org/x/sys/unix"
)

const permissionHint = "run with sudo or add the udev rule from the README"

var hidrawClassDir = "/sys/class/hidraw"

func findDevice() (usbDevice, []hid.DeviceInfo, error) {
	infos, err := enumerate()
	if err != nil {
		return usbDevice{}, nil, err
	}

	d, err := singleDevice(infos, func(h hid.DeviceInfo) (string, error) {
		parent, err := usbParent(filepath.Join(hidrawClassDir, filepath.Base(h.Path), "device"))
		if err != nil {
			return "", err
		}

		return parent, checkUSBIdentity(parent)
	})

	return d, infos, err
}

// enrichHIDInfo replaces the dependency's Linux Usage with the first top-level
// Usage from the sysfs report descriptor. The library's reportparser treats
// Usage 0 as unset, so an OTA descriptor (Usage 0 followed by Usage 1) was
// reported as Usage 1 and rejected by pair.
func enrichHIDInfo(h *hid.DeviceInfo) error {
	path := filepath.Join(hidrawClassDir, filepath.Base(h.Path), "device", "report_descriptor")

	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	page, usage, err := descriptorUsage(b)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	h.UsagePage, h.Usage = page, usage

	return nil
}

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

// usbParent returns the sysfs path of the USB device, which names the port.
// The HID device sits below the interface, and the interface below the device.
func usbParent(hidDevice string) (string, error) {
	path, err := filepath.EvalSymlinks(hidDevice)
	if err != nil {
		return "", err
	}

	path = filepath.Dir(filepath.Dir(path))

	uevent, err := os.ReadFile(filepath.Join(path, "uevent"))
	if err != nil {
		return "", err
	}

	if !strings.Contains("\n"+string(uevent), "\nDEVTYPE=usb_device\n") {
		return "", errors.New("HID interface has no USB device parent")
	}

	return path, nil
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
