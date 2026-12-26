package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// Keep the update sequence independent of the system HID and console APIs.
type updater struct {
	discover                   func() (attachment, error)
	open                       func(attachment) (*session, error)
	prepareLoader              func(attachment) (loaderWaiter, error)
	ensureIdle                 func() error
	confirm                    func(*firmware.Image) error
	out                        io.Writer
	siCompatibleLightingSource bool
}

// Factory Main 7.2.2.8 was released together with RF 1.0.4.8, and the only
// tested upgrade ran with SI 3.6.0.5. This program can update RF but not SI, so
// an older SI is only worth a warning.
const (
	minMainRFVersion = 0x1048
	testedSIVersion  = 0x3605
)

func checkTransition(a attachment, id identity, img *firmware.Image) error {
	if img == nil || img.Target != firmware.Main || img.Legacy || a.kind != firmware.RF {
		return nil
	}

	if id.version < minMainRFVersion {
		return fmt.Errorf("RF %s is too old for this Main image; update rf to %s or newer first", firmware.FormatVersion(id.version), firmware.FormatVersion(minMainRFVersion))
	}

	return nil
}

func (u *updater) checkBinding(a attachment) error {
	now, err := u.discover()
	if err != nil {
		return err
	}

	if now != a {
		return errors.New("USB attachment changed")
	}

	return nil
}

func (u *updater) identify(ctx context.Context, s *session) (identity, error) {
	if err := u.checkBinding(s.attachment); err != nil {
		return identity{}, err
	}

	id, err := probe(ctx, s)
	if err != nil {
		return id, err
	}

	return id, u.checkBinding(s.attachment)
}

// Recheck the same open handles after the user has reviewed the plan.
func (u *updater) commit(ctx context.Context, s *session, first identity, w loaderWaiter, img *firmware.Image) error {
	if err := u.ensureIdle(); err != nil {
		return err
	}

	id, err := u.identify(ctx, s)
	if err != nil {
		return err
	}

	// The SI version can arrive late and does not identify the device.
	first.si = id.si
	if id != first {
		return errors.New("device, active image or paired controller changed before update")
	}

	if err := checkTransition(s.attachment, id, img); err != nil {
		return err
	}

	fmt.Fprintln(u.out, "Starting OTA. Do not disconnect the device.")

	if img.Target == firmware.Main {
		err = u.programMain(ctx, s, w, img, legacyMain(id.main))
	} else {
		err = s.program(ctx, img, u.out, legacyMain(id.main))
	}

	if errors.Is(err, errNotActivated) {
		return fmt.Errorf("%w. Keep the cable connected. The controller should restart by itself within two minutes, then run inspect", err)
	}

	if err != nil {
		return fmt.Errorf("%w. Device state is uncertain. Keep power connected and do not retry automatically", err)
	}

	return nil
}

func (u *updater) checkReturn(ctx context.Context, old attachment, id identity, img *firmware.Image) (identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	var last error

	for {
		select {
		case <-ctx.Done():
			return identity{}, fmt.Errorf("could not verify the installed image after restart (%v): %w", last, ctx.Err())
		case <-time.After(time.Second):
		}

		a, err := u.discover()
		if err != nil {
			last = err
			continue
		}

		if a.location != old.location || a.kind != old.kind {
			return identity{}, errors.New("different USB port or target after restart")
		}

		s, err := u.open(a)
		if err != nil {
			last = err
			continue
		}

		got, err := u.identify(ctx, s)
		s.close()

		if err != nil {
			last = err
			continue
		}

		if got.uid != id.uid {
			return identity{}, errors.New("board identity changed after restart")
		}

		// Main reports only its version, which custom builds may keep. It
		// learns the radio version some time after the start.
		if img.Target == firmware.Main {
			if (img.Legacy && got.main != 0x7154) || (!img.Legacy && legacyMain(got.main)) {
				last = fmt.Errorf("unexpected Main %s after restart", firmware.FormatVersion(got.main))
				continue
			}

			if got.version != id.version || got.crc != id.crc {
				last = fmt.Errorf("radio reports %s with CRC %08x", firmware.FormatVersion(got.version), got.crc)
				continue
			}

			return got, nil
		}

		if got.main != id.main {
			return identity{}, errors.New("the Main version changed after restart")
		}

		if got.crc != img.CRC {
			last = fmt.Errorf("active CRC %08x, expected %08x", got.crc, img.CRC)
			continue
		}

		return got, nil
	}
}

func (u *updater) run(ctx context.Context, img *firmware.Image, writeEnabled bool) error {
	if img != nil && img.Target == firmware.SI && writeEnabled {
		return errors.New("SI writes require the dedicated native SI workflow")
	}

	a, err := u.discover()
	if err != nil {
		return err
	}

	if img != nil && img.Target.Connection() != a.kind {
		return fmt.Errorf("connected %s, requested %s", a.kind, img.Target)
	}

	s, err := u.open(a)
	if err != nil {
		return err
	}
	defer s.close()

	id, err := u.identify(ctx, s)
	if err != nil {
		return err
	}

	fmt.Fprintf(u.out, "Vader 5 Pro F5 at %s\nMain %s, SI %s, %s %s, active CRC %08x\n", a.location, firmware.FormatVersion(id.main), firmware.FormatVersion(id.si), a.kind, firmware.FormatVersion(id.version), id.crc)

	if img == nil {
		return nil
	}

	if img.Target == firmware.SI {
		if a.kind != firmware.RF {
			return errors.New("SI requires wired controller")
		}

		if u.siCompatibleLightingSource {
			want := firmware.SIVersion(img)
			if want != 0x3518 && want != 0x3605 {
				return errors.New("unverified SI image")
			}

			if err := validateSINormalTransition(a, id, want, want == 0x3605); err != nil {
				return err
			}

			fmt.Fprintln(u.out, "Compatible lighting source: exact stock reference validated; physical payload compatibility NOT checked in dry-run. A fresh backup and source validation are required before any erase/program.")
		} else if err := checkSITransition(id, img); err != nil {
			return err
		}

		fmt.Fprintf(u.out, "Dry run: SI %s -> %s; no update mode entered, no flash written.\n", firmware.FormatVersion(id.si), firmware.FormatVersion(firmware.SIVersion(img)))

		return nil
	}

	if err := checkTransition(a, id, img); err != nil {
		return err
	}

	if img.Target == firmware.Main && !img.Legacy && id.si < testedSIVersion {
		fmt.Fprintf(u.out, "Warning: SI %s is older than %s, the version this Main was tested with. Consider updating it with Flydigi's software first.\n", firmware.FormatVersion(id.si), firmware.FormatVersion(testedSIVersion))
	}

	if img.Target != firmware.Main && img.CRC == id.crc {
		fmt.Fprintln(u.out, "Active image CRC already matches. No update requested.")
		return nil
	}

	var w loaderWaiter

	if img.Target == firmware.Main {
		w, err = u.prepareLoader(a)
		if err != nil {
			return fmt.Errorf("prepare Main update: %w", err)
		}
		defer w.Close()
	}

	if !writeEnabled && img.Target == firmware.Main {
		fmt.Fprintf(u.out, "Dry run: would replace Main %s with the image, CRC %08x. No update requested.\n", firmware.FormatVersion(id.main), img.CRC)
		return nil
	}

	if !writeEnabled {
		fmt.Fprintf(u.out, "Dry run: would update %s, CRC %08x -> %08x. No update requested.\n", img.Target, id.crc, img.CRC)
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

	s.close()

	if img.Target == firmware.Main {
		fmt.Fprintln(u.out, "Main image written and verified in the spare slot. Waiting for the restart...")
	} else {
		fmt.Fprintln(u.out, "Device reported OTA success. Waiting for the installed image CRC...")
	}

	after, err := u.checkReturn(ctx, a, id, img)
	if err != nil {
		return err
	}

	if img.Target == firmware.Main {
		fmt.Fprintf(u.out, "Controller returned with Main %s (was %s).\n", firmware.FormatVersion(after.main), firmware.FormatVersion(id.main))

		if after.main == id.main {
			fmt.Fprintln(u.out, "The version did not change. The controller cannot report which Main image is running.")
		}

		return nil
	}

	fmt.Fprintf(u.out, "Verified %s %s after restart, active CRC %08x\n", a.kind, firmware.FormatVersion(after.version), after.crc)

	return nil
}
