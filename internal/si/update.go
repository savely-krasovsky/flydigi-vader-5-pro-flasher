package si

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// switchFrame is the legacy report that switches the SI chip to BR23 mode:
// command 0x1f with argument 2, the checksum right after it, report ID 0 in
// front.
func switchFrame() []byte {
	b := make([]byte, 33)
	copy(b, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

	return b
}

// validateNormalIdentity is ValidateTransition for a regular update.
func validateNormalIdentity(at device.Attachment, id device.Identity, target uint16) error {
	return ValidateTransition(at, id, target, false)
}

// ValidateTransition checks that the wired controller may be updated to
// target. sameStockRestore is the rewrite of 3.6.0.5 over a 3.6.0.5 with
// changed lighting colors.
func ValidateTransition(at device.Attachment, id device.Identity, target uint16, sameStockRestore bool) error {
	allowed := normalSourceAllowed(id.SI, target)
	if sameStockRestore {
		allowed = id.SI == firmware.SI3605 && target == firmware.SI3605
	}

	if at.Kind != firmware.RF || id.Main != mainLegacy || !allowed || id.Version != rfVersion {
		return fmt.Errorf(
			"an SI update to %s needs a wired controller with Main 7.1.5.4, RF 1.0.4.8 and a supported installed SI; got Main %s, SI %s, RF %s",
			firmware.FormatVersion(target),
			firmware.FormatVersion(id.Main),
			firmware.FormatVersion(id.SI),
			firmware.FormatVersion(id.Version),
		)
	}

	return nil
}

// verifyReturn checks that the same controller came back on the same port and
// reports the target SI version.
func verifyReturn(before, after device.Attachment, old, id device.Identity, target uint16) error {
	if before.Location != after.Location || after.Kind != firmware.RF ||
		id.UID != old.UID || id.Main != old.Main || id.Version != old.Version || id.CRC != old.CRC || id.SI != target ||
		!normalSourceAllowed(old.SI, target) {
		return errors.New("the controller came back on another port, as another board, with changed Main or RF, or without the target SI version")
	}

	return nil
}

// waitNormal waits up to a minute for the updated controller.
func waitNormal(ctx context.Context, before device.Attachment, old device.Identity, target uint16) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var last error

	for {
		at, err := device.Discover()
		if err == nil && at.Location == before.Location && at.Kind == firmware.RF {
			session, err := device.Open(at)
			if err == nil {
				id, err := device.Probe(ctx, session)
				session.Close()

				if err == nil {
					if id.UID != old.UID {
						return errors.New("another board came back")
					}

					if err = verifyReturn(before, at, old, id, target); err == nil {
						fmt.Fprintf(
							messages,
							"The controller is back: Main %s, SI %s, RF %s.\n",
							firmware.FormatVersion(id.Main),
							firmware.FormatVersion(id.SI),
							firmware.FormatVersion(id.Version),
						)

						return nil
					}
				}

				last = err
			} else {
				last = err
			}
		} else {
			last = err
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf(
				"the controller did not come back after the restart: %w (last check: %v)",
				ctx.Err(),
				last,
			)
		case <-time.After(time.Second):
		}
	}
}

// UpdateOptions names the files of an update.
type UpdateOptions struct {
	Loader string // BR23 RAM loader
	Source string // factory image of the installed version, optional
	Target string // factory image to install
	Backup string // new file for the full flash

	// CompatibleLightingSource also accepts an installed SI 3.6.0.5 with changed
	// lighting colors. It requires Source.
	CompatibleLightingSource bool

	// Confirm is asked after the backup and before the first erase.
	Confirm func(*firmware.Image) error
}

// Update replaces the SI firmware of the wired controller. It identifies the
// controller, switches the SI chip to BR23 mode, saves its flash, asks for
// confirmation, writes, verifies, restarts and checks the reported version.
// The USB lock is held all the way.
func Update(ctx context.Context, opts UpdateOptions) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("SI updates need Linux or Windows (experimental)")
	}

	if err := preflightEntry(); err != nil {
		return err
	}

	if opts.Loader == "" || opts.Target == "" || opts.Backup == "" {
		return errors.New("SI requires --loader and --backup")
	}

	loader, err := os.ReadFile(opts.Loader)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(loader); err != nil {
		return err
	}

	target, err := firmware.Read(opts.Target)
	if err != nil {
		return err
	}

	versionTarget := firmware.SIVersion(target)
	if target.Target != firmware.SI || len(stockSources(versionTarget)) == 0 {
		return errors.New("the target must be factory SI 3.5.1.8 or 3.6.0.5")
	}

	sameStockRestore := opts.CompatibleLightingSource && versionTarget == firmware.SI3605

	targetPayload, err := firmware.SIPayload(target)
	if err != nil {
		return err
	}

	dest, err := prepareBackupDestination(opts.Backup)
	if err != nil {
		return err
	}
	defer dest.close()

	ctrl, err := identifyController(ctx, realController)
	if err != nil {
		return err
	}
	defer ctrl.close()

	at, session, id := ctrl.at, ctrl.session, ctrl.id

	if err := ValidateTransition(at, id, versionTarget, sameStockRestore); err != nil {
		return err
	}

	reference, err := CompatibleSourceReference(opts.Source, id.SI, opts.CompatibleLightingSource)
	if err != nil {
		return err
	}

	if !ctrl.stillAttached() {
		return errors.New("the controller was reconnected before the switch to BR23 mode")
	}

	fmt.Fprintln(
		messages,
		"Controller identified. Switching the SI chip to BR23 mode for the backup; nothing is written yet.",
	)

	if err := enterBR23(ctx, session); err != nil {
		return err
	}

	session.Close()

	job := flashJob{
		sourceVersion: id.SI,
		loader:        loader,
		target:        target,
		payload:       targetPayload,
		reference:     reference,
		save:          dest.save,
		confirm:       opts.Confirm,
	}
	if err := job.run(ctx, at.Location, withDeviceLocked, retryablePrewriteRead); err != nil {
		return recoverRefusal(ctx, at, id, err, resetLoaderLocked, waitBackupReturn)
	}
	// The chip may drop off USB before it answers the reset, so an error is
	// only reported. What counts is the version the controller comes back with.
	if err := resetLoaderLocked(ctx, at.Location); err != nil {
		fmt.Fprintf(messages, "Restart request: %v. Waiting for the controller.\n", err)
	}

	if sameStockRestore {
		return waitBackupReturn(ctx, at, id)
	}

	return waitNormal(ctx, at, id, versionTarget)
}

// recoverRefusal restarts the controller after an update that was refused
// before the first erase, and waits for it to come back unchanged. The update
// still fails, except when the flash already held the target. Any other
// failure is returned as it is, without a restart.
func recoverRefusal(
	ctx context.Context,
	at device.Attachment,
	id device.Identity,
	failure error,
	reset func(context.Context, string) error,
	wait func(context.Context, device.Attachment, device.Identity) error,
) error {
	var refusal *preWriteRefusal
	if !errors.As(failure, &refusal) {
		return failure
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%v; nothing was written to flash; the restart was cancelled: %w", failure, err)
	}

	if errors.Is(failure, errAlreadyFactory) {
		fmt.Fprintln(messages, "The flash already holds the target SI. Restarting the controller without writing.")
	} else {
		fmt.Fprintln(messages, "The SI update was refused before writing. Restarting the controller.")
	}

	if err := reset(ctx, at.Location); err != nil {
		fmt.Fprintf(messages, "Restart request: %v. Waiting for the controller.\n", err)
	}

	if err := wait(ctx, at, id); err != nil {
		fmt.Fprintf(messages, "SI_PREWRITE_RETURN_UNVERIFIED backup_saved=%t\n", refusal.backupSaved)
		return fmt.Errorf("%v; nothing was written to flash; the controller did not come back: %w", failure, err)
	}

	if errors.Is(failure, errAlreadyFactory) {
		fmt.Fprintln(messages, "SI_NOOP_RETURN_VERIFIED backup_saved=true")
		return nil
	}

	fmt.Fprintf(messages, "SI_PREWRITE_RETURN_VERIFIED backup_saved=%t\n", refusal.backupSaved)

	return fmt.Errorf("%w; nothing was written to flash and the controller is back unchanged", failure)
}

// CheckTransition tells whether the controller may be updated to img. The dry
// run uses it.
func CheckTransition(id device.Identity, img *firmware.Image) error {
	want := firmware.SIVersion(img)
	if want == 0 {
		return errors.New("not a known SI image")
	}

	if id.Main != mainLegacy || !normalSourceAllowed(id.SI, want) || id.Version != rfVersion {
		return fmt.Errorf(
			"untested SI transition: Main %s, SI %s -> %s, RF %s",
			firmware.FormatVersion(id.Main),
			firmware.FormatVersion(id.SI),
			firmware.FormatVersion(want),
			firmware.FormatVersion(id.Version),
		)
	}

	return nil
}
