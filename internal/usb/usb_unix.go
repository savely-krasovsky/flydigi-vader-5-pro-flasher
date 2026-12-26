//go:build linux || darwin

package usb

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/telesma-app/hid"
	"golang.org/x/sys/unix"
)

// A fixed path, so that sessions of different users exclude each other.
const lockPath = "/tmp/flydigi-vader-5-pro-flasher.lock"

// OpenHID opens a HID interface.
func OpenHID(path string, _ time.Duration) (*hid.Device, error) {
	// Reads are bounded by their contexts here.
	d, err := hid.OpenPath(path)
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("%w (%s)", err, PermissionHint)
	}

	if err != nil {
		return nil, err
	}

	return d, nil
}

// Lock excludes other sessions of this program until it is released.
func Lock() (func(), error) {
	// Create the file separately. Linux can refuse O_CREAT on an existing file
	// of another user in /tmp, even to root.
	f, err := os.OpenFile(lockPath, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.OpenFile(lockPath, os.O_RDONLY|os.O_CREATE|unix.O_NOFOLLOW, 0o644)
	}

	if err != nil {
		return nil, err
	}

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()

		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("another flydigi-vader-5-pro-flasher session is running")
		}

		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}

	return func() { f.Close() }, nil
}
