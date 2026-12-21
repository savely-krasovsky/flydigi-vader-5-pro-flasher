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

// Each supported system provides findDevice, openHID, prepareLoader, lockDevice
// and processes.

// usbDevice is the physical USB device that owns the HID interfaces.
// The location names the port and must stay the same after a restart.
type usbDevice struct {
	id, location string
}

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
		// The library yields a nil device for metadata errors of unrelated HID
		// nodes that did not match the VID and PID filters.
		if h == nil {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("HID metadata: %w", err)
		}

		if err := enrichHIDInfo(h); err != nil {
			return nil, fmt.Errorf("HID metadata: %w", err)
		}

		if !relevant(h) {
			continue
		}

		infos = append(infos, *h)
	}

	return infos, nil
}

// singleDevice resolves the USB parent of every interface with parentOf and
// requires all of them to belong to one device. The parent is also its location.
func singleDevice(infos []hid.DeviceInfo, parentOf func(hid.DeviceInfo) (string, error)) (usbDevice, error) {
	var d usbDevice

	for i := range infos {
		parent, err := parentOf(infos[i])
		if err != nil {
			return d, fmt.Errorf("USB location: %w", err)
		}

		if parent == "" {
			return d, errors.New("missing USB location")
		}

		if d.id != "" && d.id != parent {
			return d, errors.New("multiple F5 USB devices, connect only one cable or receiver")
		}

		d = usbDevice{id: parent, location: parent}
		infos[i].ParentDeviceID = parent
	}

	if d.id == "" {
		return d, errors.New("no F5 (37D7:2401) HID device found")
	}

	return d, nil
}

// pair expects ParentDeviceID to hold the USB device ID of each interface.
func pair(d usbDevice, infos []hid.DeviceInfo) (attachment, error) {
	a := attachment{location: d.location}

	for _, h := range infos {
		if !relevant(&h) {
			continue
		}

		if h.Path == "" || d.id == "" || h.ParentDeviceID != d.id {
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
	d, infos, err := findDevice()
	if err != nil {
		return attachment{}, err
	}

	return pair(d, infos)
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
	release, err := lockDevice()
	if err != nil {
		return err
	}
	defer release()

	u := updater{
		discover:      discover,
		open:          openDevice,
		prepareLoader: prepareLoader,
		ensureIdle:    ensureIdle,
		confirm:       confirm,
		out:           os.Stdout,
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
