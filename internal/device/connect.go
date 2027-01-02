package device

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/telesma-app/hid"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

func relevant(h *hid.DeviceInfo) bool {
	return h.UsagePage == 0xffa0 || h.UsagePage == 0xffef || h.UsagePage == 0xffee
}

// enumerate lists the configuration and OTA interfaces of all F5 devices.
func enumerate() ([]hid.DeviceInfo, error) {
	var infos []hid.DeviceInfo

	for h, err := range hid.Enumerate(hid.WithVendorID(usb.VendorID), hid.WithProductID(usb.ProductID)) {
		// An error without a device belongs to one that could not be identified.
		if h == nil || !relevant(h) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("HID metadata: %w", err)
		}

		infos = append(infos, *h)
	}

	return infos, nil
}

// ErrNotFound is returned when no controller or receiver is connected.
var ErrNotFound = errors.New("no Vader 5 Pro found (USB 37D7:2401); connect the controller with a data cable, or the receiver alone")

// singleDevice requires all interfaces to belong to one USB device and returns
// its location, which names the port and stays the same after a restart.
func singleDevice(infos []hid.DeviceInfo) (string, error) {
	var location string

	for _, h := range infos {
		if h.USBLocation.Err != nil {
			return "", fmt.Errorf("USB location: %w", h.USBLocation.Err)
		}

		if h.USBLocation.Value == nil || *h.USBLocation.Value == "" {
			return "", errors.New("missing USB location")
		}

		if location != "" && location != *h.USBLocation.Value {
			return "", errors.New("multiple F5 USB devices, connect only one cable or receiver")
		}

		location = *h.USBLocation.Value
	}

	if location == "" {
		return "", ErrNotFound
	}

	return location, nil
}

func pair(location string, infos []hid.DeviceInfo) (Attachment, error) {
	a := Attachment{Location: location}

	for _, h := range infos {
		if !relevant(&h) {
			continue
		}

		if h.Path == "" || location == "" || h.USBLocation.Value == nil || *h.USBLocation.Value != location {
			return a, errors.New("could not match HID interface to USB parent")
		}

		switch h.UsagePage {
		case 0xffa0:
			if h.Usage != 1 || a.configPath != "" {
				return a, errors.New("unexpected or duplicate FFA0 interface")
			}

			a.configPath = h.Path
		case 0xffef, 0xffee:
			if h.Usage != 0 || a.OTAPath != "" {
				return a, errors.New("unexpected or duplicate OTA interface")
			}

			a.Kind = firmware.RF
			if h.UsagePage == 0xffee {
				a.Kind = firmware.Dongle
			}

			a.OTAPath = h.Path
		}
	}

	if a.configPath == "" || a.OTAPath == "" || a.configPath == a.OTAPath {
		return a, errors.New("expected one FFA0 interface and one distinct FFEF or FFEE interface")
	}

	return a, nil
}

// Discover finds the only connected controller or receiver.
func Discover() (Attachment, error) {
	infos, err := enumerate()
	if err != nil {
		return Attachment{}, err
	}

	location, err := singleDevice(infos)
	if err != nil {
		return Attachment{}, err
	}

	if err := usb.CheckIdentity(location); err != nil {
		return Attachment{}, err
	}

	return pair(location, infos)
}

// Open opens both HID interfaces of a device.
func Open(a Attachment) (*Session, error) {
	cfg, err := usb.OpenHID(a.configPath, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("open FFA0: %w", err)
	}

	ota, err := usb.OpenHID(a.OTAPath, 21*time.Second)
	if err != nil {
		cfg.Close()
		return nil, fmt.Errorf("open OTA: %w", err)
	}

	closeBoth := sync.OnceFunc(func() {
		ota.Close()
		cfg.Close()
	})

	return &Session{a, cfg, ota, closeBoth}, nil
}

// Programs known to talk to the controller, without the Windows extension.
var conflicting = []string{"steam", "steam_osx", "vadersteam", "flydigispacestation", "padctl", "openflydigi"}

func conflicts(process string) bool {
	return slices.Contains(conflicting, strings.TrimSuffix(strings.ToLower(process), ".exe"))
}

// EnsureIdle fails while a program that uses the controller is running.
func EnsureIdle() error {
	names, err := usb.Processes()
	if err != nil {
		return fmt.Errorf("list processes: %w", err)
	}

	for _, name := range names {
		if conflicts(name) {
			return fmt.Errorf("close %s before flashing", name)
		}
	}

	return nil
}
