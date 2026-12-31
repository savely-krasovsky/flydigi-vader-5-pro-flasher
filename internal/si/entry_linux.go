package si

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// isolatedUSBTree tells whether the bus holds only the target, the hubs above
// it and the root hub. Interface authorization is switched for the whole bus,
// so other devices on it would be affected.
func isolatedUSBTree(entries []string, target string) bool {
	if target == "" || strings.Contains(target, ":") {
		return false
	}

	seen := false

	for _, entry := range entries {
		if strings.Contains(entry, ":") {
			continue
		}

		if entry == target {
			seen = true
			continue
		}

		if !strings.HasPrefix(target, entry+".") {
			return false
		}
	}

	return seen
}

func enterBR23(ctx context.Context, s *device.Session) error {
	return enterBR23With(ctx, s, requestEntry)
}

func enterBR23With(ctx context.Context, s *device.Session, request func(context.Context, *device.Session) error) (err error) {
	loc, err := filepath.EvalSymlinks(s.Location)
	if err != nil {
		return err
	}

	bus, err := usb.Attribute(loc, "busnum")
	if err != nil || bus == "" {
		return errors.New("cannot find the USB bus of the controller")
	}

	base := filepath.Base(loc)
	if !strings.HasPrefix(base, bus+"-") {
		return errors.New("unexpected USB location of the controller")
	}

	entries, err := filepath.Glob("/sys/bus/usb/devices/" + bus + "-*")
	if err != nil {
		return err
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, filepath.Base(e))
	}

	if !isolatedUSBTree(names, base) {
		return errors.New("SI entry requires a USB bus with only the controller and its upstream hubs: disconnect the other devices of this bus or use a port of another USB host controller (an extra hub does not help)")
	}

	root := filepath.Join("/sys/bus/usb/devices", "usb"+bus, "interface_authorized_default")

	old, err := usb.Attribute(filepath.Dir(root), filepath.Base(root))
	if err != nil || old != "1" {
		return errors.New("unexpected USB interface authorization default")
	}

	// An interrupt would otherwise end the process at once and leave the
	// whole bus without interface authorization until a restart.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, unix.SIGTERM)
	defer stop()

	if err := os.WriteFile(root, []byte("0\n"), 0); err != nil {
		return fmt.Errorf("authorizing the SI loader interface needs root: %w", err)
	}
	defer func() {
		if restore := os.WriteFile(root, []byte("1\n"), 0); restore != nil {
			err = errors.Join(err, fmt.Errorf("restore USB interface authorization default: %w", restore))
		}
	}()

	if err := request(ctx, s); err != nil {
		return err
	}

	s.Close()

	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	iface := filepath.Join(loc, base+":1.0")
	for {
		id, _, idErr := usb.Numbers(loc)
		if idErr == nil && id == loaderUSB {
			class, classErr := usb.Attribute(iface, "bInterfaceClass")

			auth, authErr := usb.Attribute(iface, "authorized")
			if classErr == nil && authErr == nil {
				if class != "08" || auth != "0" {
					return errors.New("unexpected BR23 interface identity or authorization")
				}

				break
			}
		}

		select {
		case <-wait.Done():
			if err := ctx.Err(); err != nil {
				return err
			}

			return errors.New("the SI chip did not appear in BR23 mode on the port of the controller")
		case <-time.After(100 * time.Millisecond):
		}
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Second):
	}

	id, _, err := usb.Numbers(loc)
	if err != nil || id != loaderUSB {
		return errors.New("the BR23 device changed before its interface was authorized")
	}

	if err := os.WriteFile(filepath.Join(iface, "authorized"), []byte("1\n"), 0); err != nil {
		return err
	}

	if _, err := os.Stat(filepath.Join(iface, "driver")); os.IsNotExist(err) {
		if err := os.WriteFile("/sys/bus/usb/drivers_probe", []byte(base+":1.0\n"), 0); err != nil {
			return err
		}
	}

	waitSG, cancelSG := context.WithTimeout(ctx, 15*time.Second)
	defer cancelSG()

	for {
		if _, err := findSG(loc, "/sys/class/scsi_generic"); err == nil {
			return nil
		}

		select {
		case <-waitSG.Done():
			if err := ctx.Err(); err != nil {
				return err
			}

			return errors.New("the BR23 device has no SCSI node; nothing was written to flash")
		case <-time.After(250 * time.Millisecond):
		}
	}
}
