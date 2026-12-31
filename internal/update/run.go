package update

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

// Options selects what Run may do with an image.
type Options struct {
	// Without Write the device is only checked.
	Write   bool
	Confirm func(*firmware.Image) error

	// A dry run may accept a lighting-only variant of the stock SI firmware at
	// Source, see si.CompatibleSourceReference.
	SICompatibleLightingSource bool
	Source                     string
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

// Run checks the connected device and updates it with the image. It only
// shows the device without an image.
func Run(ctx context.Context, img *firmware.Image, o Options) error {
	if o.SICompatibleLightingSource {
		if o.Write || img == nil || img.Target != firmware.SI {
			return errors.New("compatible lighting dry-run requires SI target and --dry-run")
		}

		if _, err := si.CompatibleSourceReference(o.Source, firmware.SI3605, true); err != nil {
			return err
		}
	}

	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	u := newUpdater()
	u.confirm = o.Confirm
	u.siCompatibleLightingSource = o.SICompatibleLightingSource

	return u.run(ctx, img, o.Write)
}

// Dump saves a part of the Main flash of the connected controller.
func Dump(ctx context.Context, o DumpOptions) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	u := newUpdater()

	return u.dump(ctx, o)
}
