package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/telesma-app/hid"
	"golang.org/x/term"
)

const (
	vendorID  = 0x37d7
	productID = 0x2401
)

// Each supported system provides checkUSBIdentity, openHID, prepareLoader,
// lockDevice and processes.

type hidPort interface {
	port
	io.Closer
}

func relevant(h *hid.DeviceInfo) bool {
	return h.UsagePage == 0xffa0 || h.UsagePage == 0xffef || h.UsagePage == 0xffee
}

// enumerate lists the configuration and OTA interfaces of all F5 devices.
func enumerate() ([]hid.DeviceInfo, error) {
	var infos []hid.DeviceInfo

	for h, err := range hid.Enumerate(hid.WithVendorID(vendorID), hid.WithProductID(productID)) {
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
		return "", errors.New("no F5 (37D7:2401) HID device found")
	}

	return location, nil
}

func pair(location string, infos []hid.DeviceInfo) (attachment, error) {
	a := attachment{location: location}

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
			if h.Usage != 0 || a.otaPath != "" {
				return a, errors.New("unexpected or duplicate OTA interface")
			}

			a.kind = rf
			if h.UsagePage == 0xffee {
				a.kind = dongle
			}

			a.otaPath = h.Path
		}
	}

	if a.configPath == "" || a.otaPath == "" || a.configPath == a.otaPath {
		return a, errors.New("expected one FFA0 interface and one distinct FFEF or FFEE interface")
	}

	return a, nil
}

func discover() (attachment, error) {
	infos, err := enumerate()
	if err != nil {
		return attachment{}, err
	}

	location, err := singleDevice(infos)
	if err != nil {
		return attachment{}, err
	}

	if err := checkUSBIdentity(location); err != nil {
		return attachment{}, err
	}

	return pair(location, infos)
}

func openDevice(a attachment) (*session, error) {
	cfg, err := openHID(a.configPath, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("open FFA0: %w", err)
	}

	ota, err := openHID(a.otaPath, 21*time.Second)
	if err != nil {
		cfg.Close()
		return nil, fmt.Errorf("open OTA: %w", err)
	}

	closeBoth := sync.OnceFunc(func() {
		ota.Close()
		cfg.Close()
	})

	return &session{a, cfg, ota, closeBoth}, nil
}

func runConnected(ctx context.Context, o options, img *image) error {
	if o.compatibleLightingSource {
		if !o.dry || img == nil || img.target != siChip {
			return errors.New("compatible lighting dry-run requires SI target and --dry-run")
		}

		if _, err := siCompatibleSourceReference(o.source, 0x3605, true); err != nil {
			return err
		}
	}

	release, err := lockDevice()
	if err != nil {
		return err
	}
	defer release()

	u := updater{
		discover:                   discover,
		open:                       openDevice,
		prepareLoader:              prepareLoader,
		ensureIdle:                 ensureIdle,
		confirm:                    confirm,
		out:                        os.Stdout,
		siCompatibleLightingSource: o.compatibleLightingSource,
	}

	if o.cmd == "dump" {
		return u.dump(ctx, o)
	}

	return u.run(ctx, img, o.cmd == "flash" && !o.dry)
}

func confirm(img *image) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("flash requires an interactive console")
	}

	challenge := fmt.Sprintf("FLASH %s %x", img.target, img.digest[:4])
	fmt.Printf("Experimental firmware update. A failed update may leave the device unusable.\nClose games and controller apps. Keep the USB connection and power stable.\nType %q to write: ", challenge)

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil || strings.TrimRight(line, "\r\n") != challenge {
		return errors.New("cancelled before update mode")
	}

	return nil
}

// Programs known to talk to the controller, without the Windows extension.
var conflicting = []string{"steam", "steam_osx", "vadersteam", "flydigispacestation", "padctl", "openflydigi"}

func conflicts(process string) bool {
	return slices.Contains(conflicting, strings.TrimSuffix(strings.ToLower(process), ".exe"))
}

func ensureIdle() error {
	names, err := processes()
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
