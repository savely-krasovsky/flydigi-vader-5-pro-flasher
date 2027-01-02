package update

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/si"
)

// updater runs the commands of Main, the radio and the receiver. The tests
// replace what touches a device or the console.
type updater struct {
	link          device.Link
	prepareLoader func(device.Attachment) (mainloader.Waiter, error)
	confirm       func(*firmware.Image) error
	out           io.Writer
}

// Factory Main 7.2.2.8 was released together with RF 1.0.4.8, and the only
// tested upgrade ran with SI 3.6.0.5. This program can update RF but not SI, so
// an older SI is only worth a warning.
const (
	minMainRFVersion = 0x1048
	testedSIVersion  = firmware.SI3605
)

func checkTransition(a device.Attachment, id device.Identity, img *firmware.Image) error {
	if img == nil || img.Target != firmware.Main || img.Legacy || a.Kind != firmware.RF {
		return nil
	}

	if id.Version < minMainRFVersion {
		return fmt.Errorf("RF %s is too old for this Main image; update rf to %s or newer first", firmware.FormatVersion(id.Version), firmware.FormatVersion(minMainRFVersion))
	}

	return nil
}

// attachment names what is plugged in.
func attachment(kind firmware.Target) string {
	if kind == firmware.Dongle {
		return "the USB receiver"
	}

	return "the controller on a data cable"
}

// Recheck the same open handles after the user has reviewed the plan.
func (u *updater) commit(ctx context.Context, d *device.Device, w mainloader.Waiter, img *firmware.Image) error {
	if err := u.link.Idle(); err != nil {
		return err
	}

	first := d.ID

	id, err := d.Probe(ctx)
	if err != nil {
		return err
	}

	// The SI version can arrive late and does not identify the device.
	first.SI = id.SI
	if id != first {
		return errors.New("the device changed after the confirmation; nothing was written")
	}

	if err := checkTransition(d.Attachment, id, img); err != nil {
		return err
	}

	fmt.Fprintf(u.out, "About to write %d bytes to %s. Do not disconnect or interrupt.\n", len(img.Data), img.Target)

	if img.Target == firmware.Main {
		err = u.programMain(ctx, d.Session, w, img, device.LegacyMain(id.Main))
	} else {
		err = d.Session.Program(ctx, img, u.out, device.LegacyMain(id.Main))
	}

	if errors.Is(err, errNotActivated) {
		return fmt.Errorf("%w; the controller restarts by itself within two minutes, then run inspect", err)
	}

	if err != nil {
		return fmt.Errorf("the %s write was interrupted and the state of the device is unknown; keep it powered and run inspect before anything else: %w", img.Target, err)
	}

	return nil
}

// checkReturn waits for the device after its restart and tells whether it
// runs the image.
func (u *updater) checkReturn(ctx context.Context, old device.Attachment, id device.Identity, img *firmware.Image) (device.Identity, error) {
	got, err := u.link.AwaitReturn(ctx, old, func(got device.Identity) error {
		if got.UID != id.UID {
			return fmt.Errorf("%w: the board is not the same", device.ErrOtherDevice)
		}

		// Main reports only its version, which custom builds may keep. It
		// learns the radio version some time after the start.
		if img.Target == firmware.Main {
			if (img.Legacy && got.Main != 0x7154) || (!img.Legacy && device.LegacyMain(got.Main)) {
				return fmt.Errorf("unexpected Main %s after restart", firmware.FormatVersion(got.Main))
			}

			if got.Version != id.Version || got.CRC != id.CRC {
				return fmt.Errorf("radio reports %s with CRC %08x", firmware.FormatVersion(got.Version), got.CRC)
			}

			return nil
		}

		if got.Main != id.Main {
			return fmt.Errorf("%w: the controller reports another Main", device.ErrOtherDevice)
		}

		if got.CRC != img.CRC {
			return fmt.Errorf("active CRC %08x, expected %08x", got.CRC, img.CRC)
		}

		return nil
	})
	if err != nil {
		return got, fmt.Errorf("the image was written, but %w; reconnect the device and run inspect", err)
	}

	return got, nil
}

func (u *updater) run(ctx context.Context, img *firmware.Image, writeEnabled bool) error {
	if img != nil && img.Target == firmware.SI && writeEnabled {
		return errors.New("SI writes go through si.Flash")
	}

	d, err := u.link.Identify(ctx)
	if err != nil {
		return err
	}
	defer d.Close()

	a, id := d.Attachment, d.ID

	fmt.Fprintln(u.out, device.Describe(a, id))

	if img == nil {
		return nil
	}

	if img.Target.Connection() != a.Kind {
		return fmt.Errorf("a %s image needs %s, and %s is connected", img.Target, attachment(img.Target.Connection()), attachment(a.Kind))
	}

	if img.Target == firmware.SI {
		if err := si.CheckController(a, id); err != nil {
			return err
		}

		out.Unchanged(u.out, "dry run. The SI chip of this controller can be reached; what its flash holds is read only by flash or backup.")

		return nil
	}

	if err := checkTransition(a, id, img); err != nil {
		return err
	}

	if img.Target == firmware.Main && !img.Legacy && id.SI < testedSIVersion {
		out.Warn(u.out, "SI %s is older than %s, the version this Main was tested with. Consider updating it with Flydigi's software first.", firmware.FormatVersion(id.SI), firmware.FormatVersion(testedSIVersion))
	}

	if img.Target != firmware.Main && img.CRC == id.CRC {
		out.Unchanged(u.out, "the device already runs this image.")
		return nil
	}

	var w mainloader.Waiter

	if img.Target == firmware.Main {
		w, err = u.prepareLoader(a)
		if err != nil {
			return fmt.Errorf("the Main loader cannot be reached on this system: %w", err)
		}
		defer w.Close()
	}

	if !writeEnabled && img.Target == firmware.Main {
		out.Unchanged(u.out, "dry run. A real run would replace Main %s with the image, CRC %08x.", firmware.FormatVersion(id.Main), img.CRC)
		return nil
	}

	if !writeEnabled {
		out.Unchanged(u.out, "dry run. A real run would update %s, CRC %08x -> %08x.", img.Target, id.CRC, img.CRC)
		return nil
	}

	if err := u.link.Idle(); err != nil {
		return err
	}

	if err := u.confirm(img); err != nil {
		return err
	}

	if err := u.commit(ctx, d, w, img); err != nil {
		return err
	}

	d.Close()

	if img.Target == firmware.Main {
		fmt.Fprintln(u.out, "Written and verified. Restarting the controller and waiting for it, up to a minute.")
	} else {
		fmt.Fprintln(u.out, "Written and accepted. Waiting for the device to restart, up to a minute.")
	}

	after, err := u.checkReturn(ctx, a, id, img)
	if err != nil {
		return err
	}

	if img.Target == firmware.Main {
		if after.Main == id.Main {
			fmt.Fprintln(u.out, "The version did not change. The controller cannot report which Main image is running.")
		}
	}

	out.Done(u.out, "%s is written. The device is back with %s.", img.Target, device.Versions(a, after))

	return nil
}
