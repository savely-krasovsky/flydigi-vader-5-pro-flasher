package update

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/si"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// Options say how Flash treats the device.
type Options struct {
	// DryRun checks the image against the device and writes nothing.
	DryRun bool
	// Backup is the new file for the SI flash as it was. Empty picks a name.
	Backup string
	// Confirm is asked before the device leaves its normal mode.
	Confirm func(*firmware.Image) error
}

func newUpdater() updater {
	return updater{
		link:          device.USB,
		prepareLoader: mainloader.Prepare,
		out:           out.Stdout,
	}
}

// locked runs one command of the updater under the USB lock.
func locked(do func(*updater) error) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	u := newUpdater()

	return do(&u)
}

// ReadImage reads and checks an image file and shows what it is. The image
// tells which chip it is for; want, unless empty, has to agree.
func ReadImage(path string, want firmware.Target) (*firmware.Image, error) {
	img, err := firmware.Read(path)
	if err != nil {
		return nil, err
	}

	if want != "" && img.Target != want {
		return nil, fmt.Errorf("the image is for %s, not for %s", img.Target, want)
	}

	if img.Target == firmware.SI {
		if err = si.CheckImage(img); err != nil {
			return nil, err
		}
	}

	fmt.Fprintf(out.Stdout, "Image: %s\nSHA-256: %x\n", img.Describe(), img.Digest)

	return img, nil
}

// Inspect shows the connected device. Without one it looks for an SI chip
// that an interrupted command left in loader mode.
func Inspect(ctx context.Context) error {
	err := locked(func(u *updater) error { return u.run(ctx, nil, false) })
	if !errors.Is(err, device.ErrNotFound) {
		return err
	}

	if port, portErr := si.LoaderPort(); portErr == nil {
		return fmt.Errorf(
			"no controller answers, but its SI chip is in loader mode at %s; run `si restart` to start its firmware, or `flash IMAGE` to write it",
			port,
		)
	}

	return err
}

// Flash writes the image to its chip of the connected device, waits for the
// restart and checks what came back.
func Flash(ctx context.Context, img *firmware.Image, o Options) error {
	if o.Backup != "" && img.Target != firmware.SI {
		return errors.New("--backup is for an SI image; the other chips are not read before a write")
	}

	if img.Target == firmware.SI && !o.DryRun {
		return si.Flash(ctx, si.FlashOptions{Image: img, Backup: o.Backup, Confirm: o.Confirm})
	}

	return locked(func(u *updater) error {
		u.confirm = o.Confirm

		return u.run(ctx, img, !o.DryRun)
	})
}

// Backup saves what no image file holds and only the chip itself can give
// back: the boot code of Main with its activation records, or the whole flash
// of the SI chip. It writes nothing to the device. An empty path picks a name.
func Backup(ctx context.Context, chip firmware.Target, path string) error {
	if chip == firmware.SI {
		return si.Backup(ctx, path)
	}

	if path == "" {
		path = "main-boot-" + time.Now().Format("20060102-150405") + ".bin"
	}

	fmt.Fprintf(out.Stdout, "Backup file: %s\n", path)

	return Dump(ctx, DumpOptions{Path: path, Start: mainloader.FlashBase, Size: mainloader.BootSize})
}

// Dump saves a part of the Main flash of the connected controller.
func Dump(ctx context.Context, o DumpOptions) error {
	return locked(func(u *updater) error { return u.dump(ctx, o) })
}
