package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/si"
)

// Keep the update sequence independent of the system HID and console APIs.
type updater struct {
	discover      func() (device.Attachment, error)
	open          func(device.Attachment) (*device.Session, error)
	prepareLoader func(device.Attachment) (mainloader.Waiter, error)
	ensureIdle    func() error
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

func (u *updater) checkBinding(a device.Attachment) error {
	now, err := u.discover()
	if err != nil {
		return err
	}

	if now != a {
		return errors.New("the device was reconnected during the command")
	}

	return nil
}

func (u *updater) identify(ctx context.Context, s *device.Session) (device.Identity, error) {
	if err := u.checkBinding(s.Attachment); err != nil {
		return device.Identity{}, err
	}

	id, err := device.Probe(ctx, s)
	if err != nil {
		return id, err
	}

	return id, u.checkBinding(s.Attachment)
}

// Recheck the same open handles after the user has reviewed the plan.
func (u *updater) commit(ctx context.Context, s *device.Session, first device.Identity, w mainloader.Waiter, img *firmware.Image) error {
	if err := u.ensureIdle(); err != nil {
		return err
	}

	id, err := u.identify(ctx, s)
	if err != nil {
		return err
	}

	// The SI version can arrive late and does not identify the device.
	first.SI = id.SI
	if id != first {
		return errors.New("the device changed after the confirmation; nothing was written")
	}

	if err := checkTransition(s.Attachment, id, img); err != nil {
		return err
	}

	fmt.Fprintf(u.out, "About to write %d bytes to %s. Do not disconnect or interrupt.\n", len(img.Data), img.Target)

	if img.Target == firmware.Main {
		err = u.programMain(ctx, s, w, img, device.LegacyMain(id.Main))
	} else {
		err = s.Program(ctx, img, u.out, device.LegacyMain(id.Main))
	}

	if errors.Is(err, errNotActivated) {
		return fmt.Errorf("%w; the controller restarts by itself within two minutes, then run inspect", err)
	}

	if err != nil {
		return fmt.Errorf("the %s write was interrupted and the state of the device is unknown; keep it powered and run inspect before anything else: %w", img.Target, err)
	}

	return nil
}

func (u *updater) checkReturn(ctx context.Context, old device.Attachment, id device.Identity, img *firmware.Image) (device.Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	var last error

	for {
		select {
		case <-ctx.Done():
			return device.Identity{}, fmt.Errorf(
				"the image was written, but the device did not come back with it within 45 seconds (last check: %v); reconnect it and run inspect",
				last,
			)
		case <-time.After(time.Second):
		}

		a, err := u.discover()
		if err != nil {
			last = err
			continue
		}

		if a.Location != old.Location || a.Kind != old.Kind {
			return device.Identity{}, errors.New("the image was written, but another device came back; run inspect")
		}

		s, err := u.open(a)
		if err != nil {
			last = err
			continue
		}

		got, err := u.identify(ctx, s)
		s.Close()

		if err != nil {
			last = err
			continue
		}

		if got.UID != id.UID {
			return device.Identity{}, errors.New("the image was written, but another board came back on the port; run inspect")
		}

		// Main reports only its version, which custom builds may keep. It
		// learns the radio version some time after the start.
		if img.Target == firmware.Main {
			if (img.Legacy && got.Main != 0x7154) || (!img.Legacy && device.LegacyMain(got.Main)) {
				last = fmt.Errorf("unexpected Main %s after restart", firmware.FormatVersion(got.Main))
				continue
			}

			if got.Version != id.Version || got.CRC != id.CRC {
				last = fmt.Errorf("radio reports %s with CRC %08x", firmware.FormatVersion(got.Version), got.CRC)
				continue
			}

			return got, nil
		}

		if got.Main != id.Main {
			return device.Identity{}, errors.New("the image was written, but the controller reports another Main; run inspect")
		}

		if got.CRC != img.CRC {
			last = fmt.Errorf("active CRC %08x, expected %08x", got.CRC, img.CRC)
			continue
		}

		return got, nil
	}
}

func (u *updater) run(ctx context.Context, img *firmware.Image, writeEnabled bool) error {
	if img != nil && img.Target == firmware.SI && writeEnabled {
		return errors.New("SI writes go through si.Flash")
	}

	a, err := u.discover()
	if err != nil {
		return err
	}

	if img != nil && img.Target.Connection() != a.Kind {
		return fmt.Errorf("a %s image needs %s, and %s is connected", img.Target, attachment(img.Target.Connection()), attachment(a.Kind))
	}

	s, err := u.open(a)
	if err != nil {
		return err
	}
	defer s.Close()

	id, err := u.identify(ctx, s)
	if err != nil {
		return err
	}

	fmt.Fprintln(u.out, device.Describe(a, id))

	if img == nil {
		return nil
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

	if err := u.ensureIdle(); err != nil {
		return err
	}

	if err := u.confirm(img); err != nil {
		return err
	}

	if err := u.commit(ctx, s, id, w, img); err != nil {
		return err
	}

	s.Close()

	if img.Target == firmware.Main {
		fmt.Fprintln(u.out, "Written and verified. Restarting the controller and waiting for it, up to 45 seconds.")
	} else {
		fmt.Fprintln(u.out, "Written and accepted. Waiting for the device to restart, up to 45 seconds.")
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
