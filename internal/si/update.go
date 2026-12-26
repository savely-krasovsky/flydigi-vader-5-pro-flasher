// Package si updates the auxiliary JieLi processor through its BR23 USB mode.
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
func siSwitchFrame() []byte {
	b := make([]byte, 33)
	copy(b, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

	return b
}

func validateSINormalIdentity(a device.Attachment, id device.Identity, target uint16) error {
	return ValidateTransition(a, id, target, false)
}

func ValidateTransition(a device.Attachment, id device.Identity, target uint16, sameStockRestore bool) error {
	source := siOppositeVersion(target)
	if sameStockRestore && target == 0x3605 {
		source = 0x3605
	}

	if a.Kind != firmware.RF || id.Main != 0x7154 || id.SI != source || source == 0 || id.Version != 0x1048 || (sameStockRestore && target != 0x3605) {
		return fmt.Errorf("native SI requires wired F5 with Main 7.1.5.4, SI %s and RF 1.0.4.8; got %s/%s/%s", firmware.FormatVersion(source), firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(id.Version))
	}

	return nil
}

func verifySIReturn(before, after device.Attachment, old, id device.Identity, target uint16) error {
	if before.Location != after.Location || after.Kind != firmware.RF || id.UID != old.UID || id.Main != old.Main || id.Version != old.Version || id.CRC != old.CRC || id.SI != target || siOppositeVersion(target) == 0 || old.SI != siOppositeVersion(target) {
		return errors.New("returned controller port, board identity, Main/RF or SI version did not match update plan")
	}

	return nil
}

func waitSINormal(ctx context.Context, before device.Attachment, old device.Identity, target uint16) error {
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

					if err = verifySIReturn(before, a, old, id, target); err == nil {
						fmt.Printf("Controller returned at same port, same board, Main %s, SI %s, RF %s.\n", firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(id.Version))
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

// Full native workflow holds one exclusive lock across normal identification,
// mode switch, guarded flash, reset and post-restart identity verification.
func Update(ctx context.Context, loaderPath, sourcePath, targetPath, backupPath string, compatibleLightingSource bool, confirm func(*firmware.Image) error) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("native SI updates currently require Linux or experimental Windows")
	}

	if err := preflightSINormalEntry(); err != nil {
		return err
	}

	if loaderPath == "" || targetPath == "" || backupPath == "" {
		return errors.New("SI requires --loader and --backup")
	}

	b, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(b); err != nil {
		return err
	}

	target, err := firmware.Read(targetPath)
	if err != nil {
		return err
	}

	versionTarget := firmware.SIVersion(target)
	if target.Target != firmware.SI || siOppositeVersion(versionTarget) == 0 {
		return errors.New("only verified stock SI 3518 / 3605 supported")
	}

	sameStockRestore := compatibleLightingSource && versionTarget == 0x3605

	versionSource := siOppositeVersion(versionTarget)
	if sameStockRestore {
		versionSource = 0x3605
	}

	reference, err := CompatibleSourceReference(sourcePath, versionSource, compatibleLightingSource)
	if err != nil {
		return err
	}

	targetPayload, err := firmware.SIPayload(target)
	if err != nil {
		return err
	}

	d, err := prepareSIBackupDestination(backupPath)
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

	now, err := device.Discover()
	if err != nil || now != a {
		return errors.New("USB attachment changed before mode switch")
	}

	fmt.Println("Verified original wired F5 and source versions. Switching to BR23 for backup and review; no flash write yet.")

	if err := enterSIPlatform(ctx, s); err != nil {
		return err
	}

	s.Close()

	if err := flashSIOpenPrepared(ctx, a.Location, b, target, targetPayload, reference, d.save, confirm, withSIOpenDeviceLocked); err != nil {
		return recoverSIRefusal(ctx, a, id, err, resetSIOpenLoaderLocked, waitSIBackupReturn)
	}
	// RUN_APP may disconnect USB before acknowledgement. Do not retry:
	// only the same board with the verified target SI version proves success.
	if err := resetSIOpenLoaderLocked(ctx, a.Location); err != nil {
		fmt.Printf("SI reset response: %v\n", err)
	}

	if sameStockRestore {
		return waitSIBackupReturn(ctx, a, id)
	}

	return waitSINormal(ctx, a, id, versionTarget)
}

// A refusal remains a nonzero command exit, even if the original controller
// was safely returned. Never retry a reset or treat a failed response alone
// as proof of return. No recovery on untyped or post-write errors.
func recoverSIRefusal(ctx context.Context, a device.Attachment, id device.Identity, failure error, reset func(context.Context, string) error, wait func(context.Context, device.Attachment, device.Identity) error) error {
	var refusal *siPreWriteRefusal
	if !errors.As(failure, &refusal) {
		return failure
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%v; no flash erase/program; automatic reset cancelled: %w", failure, err)
	}

	if errors.Is(failure, errSIAlreadyFactory) {
		fmt.Println("SI already exact factory stock; requesting one guarded restart without erase/program.")
	} else {
		fmt.Println("SI update refused before erase/program. Requesting one guarded restart; no flash write.")
	}

	if err := reset(ctx, a.Location); err != nil {
		fmt.Printf("SI refusal reset response: %v; checking unchanged controller without retry.\n", err)
	}

	if err := wait(ctx, a, id); err != nil {
		fmt.Printf("SI_PREWRITE_RETURN_UNVERIFIED backup_saved=%t\n", refusal.backupSaved)
		return fmt.Errorf("%v; no flash erase/program; normal return could not be verified; do not retry automatically: %w", failure, err)
	}

	if errors.Is(failure, errSIAlreadyFactory) {
		fmt.Println("SI_NOOP_RETURN_VERIFIED backup_saved=true")
		return nil
	}

	fmt.Printf("SI_PREWRITE_RETURN_VERIFIED backup_saved=%t\n", refusal.backupSaved)

	return fmt.Errorf("%w; original controller returned unchanged (same port, board, Main/SI/RF versions and CRC); no flash erase/program", failure)
}

// Keep dry-run and the integrated native writer on the same supported transition.
func CheckTransition(id device.Identity, img *firmware.Image) error {
	want := firmware.SIVersion(img)
	if want == 0 {
		return errors.New("unverified SI image")
	}

	if siOppositeVersion(want) == 0 || id.Main != 0x7154 || id.SI != siOppositeVersion(want) || id.Version != 0x1048 {
		return fmt.Errorf("untested SI transition: Main %s, SI %s -> %s, RF %s", firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(want), firmware.FormatVersion(id.Version))
	}

	return nil
}
