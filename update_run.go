package main

import (
	"context"
	"errors"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/si"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// runOptions selects what runUpdate may do with an image.
type runOptions struct {
	// Without write the device is only checked.
	write   bool
	confirm func(*firmware.Image) error

	// A dry run may accept a lighting-only variant of the stock SI firmware at
	// source, see CompatibleSourceReference.
	siCompatibleLightingSource bool
	source                     string
}

func newUpdater() updater {
	return updater{
		discover:      device.Discover,
		open:          device.Open,
		prepareLoader: mainloader.Prepare,
		ensureIdle:    device.EnsureIdle,
		out:           os.Stdout,
	}
}

// runUpdate checks the connected device and updates it with the image. It only
// shows the device without an image.
func runUpdate(ctx context.Context, img *firmware.Image, o runOptions) error {
	if o.siCompatibleLightingSource {
		if o.write || img == nil || img.Target != firmware.SI {
			return errors.New("compatible lighting dry-run requires SI target and --dry-run")
		}

		if _, err := si.CompatibleSourceReference(o.source, 0x3605, true); err != nil {
			return err
		}
	}

	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	u := newUpdater()
	u.confirm = o.confirm
	u.siCompatibleLightingSource = o.siCompatibleLightingSource

	return u.run(ctx, img, o.write)
}

// runDump saves a part of the Main flash of the connected controller.
func runDump(ctx context.Context, o dumpOptions) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	u := newUpdater()

	return u.dump(ctx, o)
}
