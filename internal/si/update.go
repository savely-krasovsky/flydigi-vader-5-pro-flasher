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
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// SwitchUsb 0x1f/02 is the legacy F5 SI command. Legacy packets place the
// checksum directly after the payload. Like every FFA0 request, the frame is
// the zero report ID and a full 32-byte report on all systems.
func switchFrame() []byte {
	b := make([]byte, 33)
	copy(b, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

	return b
}

func validateNormalIdentity(a device.Attachment, id device.Identity, target uint16) error {
	return ValidateTransition(a, id, target, false)
}

func ValidateTransition(a device.Attachment, id device.Identity, target uint16, sameStockRestore bool) error {
	allowed := normalSourceAllowed(id.SI, target)
	if sameStockRestore {
		allowed = id.SI == firmware.SI3605 && target == firmware.SI3605
	}

	if a.Kind != firmware.RF || id.Main != mainLegacy || !allowed || id.Version != rfVersion {
		return fmt.Errorf("native SI requires wired F5 with Main 7.1.5.4, supported SI source for target %s and RF 1.0.4.8; got %s/%s/%s", firmware.FormatVersion(target), firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(id.Version))
	}

	return nil
}

func verifyReturn(before, after device.Attachment, old, id device.Identity, target uint16) error {
	if before.Location != after.Location || after.Kind != firmware.RF ||
		id.UID != old.UID || id.Main != old.Main || id.Version != old.Version || id.CRC != old.CRC || id.SI != target ||
		!normalSourceAllowed(old.SI, target) {
		return errors.New("returned controller port, board identity, Main/RF or SI version did not match update plan")
	}

	return nil
}

func waitNormal(ctx context.Context, before device.Attachment, old device.Identity, target uint16) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var last error

	for {
		a, err := device.Discover()
		if err == nil && a.Location == before.Location && a.Kind == firmware.RF {
			s, err := device.Open(a)
			if err == nil {
				id, err := device.Probe(ctx, s)
				s.Close()

				if err == nil {
					if id.UID != old.UID {
						return errors.New("different board returned; stop")
					}

					if err = verifyReturn(before, a, old, id, target); err == nil {
						fmt.Fprintf(messages, "Controller returned at same port, same board, Main %s, SI %s, RF %s.\n", firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(id.Version))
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
			return fmt.Errorf("could not verify SI after restart: %w (last check: %v)", ctx.Err(), last)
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

// Update holds one exclusive lock across normal identification,
// mode switch, guarded flash, reset and post-restart identity verification.
func Update(ctx context.Context, o UpdateOptions) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("native SI updates currently require Linux or experimental Windows")
	}

	if err := preflightEntry(); err != nil {
		return err
	}

	if o.Loader == "" || o.Target == "" || o.Backup == "" {
		return errors.New("SI requires --loader and --backup")
	}

	b, err := os.ReadFile(o.Loader)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(b); err != nil {
		return err
	}

	target, err := firmware.Read(o.Target)
	if err != nil {
		return err
	}

	versionTarget := firmware.SIVersion(target)
	if target.Target != firmware.SI || len(stockSources(versionTarget)) == 0 {
		return errors.New("only verified stock SI 3518 / 3605 supported")
	}

	sameStockRestore := o.CompatibleLightingSource && versionTarget == firmware.SI3605

	targetPayload, err := firmware.SIPayload(target)
	if err != nil {
		return err
	}

	d, err := prepareBackupDestination(o.Backup)
	if err != nil {
		return err
	}
	defer d.close()

	if err := device.EnsureIdle(); err != nil {
		return err
	}

	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	a, err := device.Discover()
	if err != nil {
		return err
	}

	s, err := device.Open(a)
	if err != nil {
		return err
	}
	defer s.Close()

	id, err := device.Probe(ctx, s)
	if err != nil {
		return err
	}

	if err := ValidateTransition(a, id, versionTarget, sameStockRestore); err != nil {
		return err
	}

	reference, err := CompatibleSourceReference(o.Source, id.SI, o.CompatibleLightingSource)
	if err != nil {
		return err
	}

	now, err := device.Discover()
	if err != nil || now != a {
		return errors.New("USB attachment changed before mode switch")
	}

	fmt.Fprintln(messages, "Verified original wired F5 and source versions. Switching to BR23 for backup and review; no flash write yet.")

	if err := enterBR23(ctx, s); err != nil {
		return err
	}

	s.Close()

	job := flashJob{
		sourceVersion: id.SI,
		loader:        b,
		target:        target,
		payload:       targetPayload,
		reference:     reference,
		save:          d.save,
		confirm:       o.Confirm,
	}
	if err := job.run(ctx, a.Location, withDeviceLocked, retryablePrewriteRead); err != nil {
		return recoverRefusal(ctx, a, id, err, resetLoaderLocked, waitBackupReturn)
	}
	// RUN_APP may disconnect USB before acknowledgement. Do not retry:
	// only the same board with the verified target SI version proves success.
	if err := resetLoaderLocked(ctx, a.Location); err != nil {
		fmt.Fprintf(messages, "SI reset response: %v\n", err)
	}

	if sameStockRestore {
		return waitBackupReturn(ctx, a, id)
	}

	return waitNormal(ctx, a, id, versionTarget)
}

// A refusal remains a nonzero command exit, even if the original controller
// was safely returned. Never retry a reset or treat a failed response alone
// as proof of return. No recovery on untyped or post-write errors.
func recoverRefusal(
	ctx context.Context,
	a device.Attachment,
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
		return fmt.Errorf("%v; no flash erase/program; automatic reset cancelled: %w", failure, err)
	}

	if errors.Is(failure, errAlreadyFactory) {
		fmt.Fprintln(messages, "SI already exact factory stock; requesting one guarded restart without erase/program.")
	} else {
		fmt.Fprintln(messages, "SI update refused before erase/program. Requesting one guarded restart; no flash write.")
	}

	if err := reset(ctx, a.Location); err != nil {
		fmt.Fprintf(messages, "SI refusal reset response: %v; checking unchanged controller without retry.\n", err)
	}

	if err := wait(ctx, a, id); err != nil {
		fmt.Fprintf(messages, "SI_PREWRITE_RETURN_UNVERIFIED backup_saved=%t\n", refusal.backupSaved)
		return fmt.Errorf("%v; no flash erase/program; normal return could not be verified; do not retry automatically: %w", failure, err)
	}

	if errors.Is(failure, errAlreadyFactory) {
		fmt.Fprintln(messages, "SI_NOOP_RETURN_VERIFIED backup_saved=true")
		return nil
	}

	fmt.Fprintf(messages, "SI_PREWRITE_RETURN_VERIFIED backup_saved=%t\n", refusal.backupSaved)

	return fmt.Errorf("%w; original controller returned unchanged (same port, board, Main/SI/RF versions and CRC); no flash erase/program", failure)
}

// Keep dry-run and the integrated native writer on the same supported transition.
func CheckTransition(id device.Identity, img *firmware.Image) error {
	want := firmware.SIVersion(img)
	if want == 0 {
		return errors.New("unverified SI image")
	}

	if id.Main != mainLegacy || !normalSourceAllowed(id.SI, want) || id.Version != rfVersion {
		return fmt.Errorf("untested SI transition: Main %s, SI %s -> %s, RF %s", firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(want), firmware.FormatVersion(id.Version))
	}

	return nil
}
