package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/telesma-app/hid"
	"golang.org/x/sys/unix"
)

const permissionHint = "run with sudo or add the udev rule from the README"

func findDevice() (usbDevice, []hid.DeviceInfo, error) {
	infos, err := enumerate()
	if err != nil {
		return usbDevice{}, nil, err
	}

	d, err := singleDevice(infos, func(h hid.DeviceInfo) (string, error) {
		return usbParent(filepath.Join("/sys/class/hidraw", filepath.Base(h.Path), "device"))
	})

	return d, infos, err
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
