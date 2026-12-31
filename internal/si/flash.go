package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var errAlreadyFactory = errors.New("SI already exact factory stock; no writes needed")

// deviceAction works with an opened chip. Flash writes are refused until enable
// is called with true, and check fails when the USB attachment has changed.
type deviceAction func(xfer exchange, enable func(bool), check func() error) error

// deviceAccess opens the chip at a USB location for one action.
type deviceAccess func(ctx context.Context, location string, action deviceAction) error

// preWriteRefusal is an update that stopped before the first erase, with the
// loader verified and the chip still attached. The controller can then be
// restarted safely. A failure during or after writing never has this type.
type preWriteRefusal struct {
	reason      error
	backupSaved bool
}

func (e *preWriteRefusal) Error() string { return e.reason.Error() }
func (e *preWriteRefusal) Unwrap() error { return e.reason }

// checkedRefusal turns reason into a preWriteRefusal if the chip is still
// attached and the update was not cancelled.
func checkedRefusal(ctx context.Context, check func() error, reason error, backupSaved bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%v; cancelled; no flash erase/program, automatic reset not attempted: %w", reason, err)
	}

	if err := check(); err != nil {
		return fmt.Errorf("%v; BR23 attachment verification failed; no flash erase/program, automatic reset not attempted: %w", reason, err)
	}

	return &preWriteRefusal{reason: reason, backupSaved: backupSaved}
}

// flashJob is one update. The inputs were verified and the exclusive backup
// destination was reserved before entering BR23, so no file is reopened later.
type flashJob struct {
	sourceVersion uint16 // SI version the controller reported
	loader        []byte
	target        *firmware.Image
	payload       []byte // of the target

	// reference is the stock payload that a lighting-only source is compared
	// with. Without it only an exact factory source is accepted.
	reference []byte

	save    func([]byte) error
	confirm func(*firmware.Image) error
}

// run backs up, confirms, writes and verifies. Only a read that fails with a
// retryable error is repeated, never a write.
func (j flashJob) run(ctx context.Context, location string, access deviceAccess, retryable func(error) bool) error {
	versionTarget := firmware.SIVersion(j.target)
	versionSource := j.sourceVersion

	sameStockRestore := versionTarget == firmware.SI3605 && versionSource == firmware.SI3605 && len(j.reference) > 0
	if !normalSourceAllowed(versionSource, versionTarget) && !sameStockRestore {
		return errors.New("unsupported SI source/target pair")
	}

	entered := false

	err := access(ctx, location, func(xfer exchange, enable func(bool), check func() error) error {
		entered = true

		if err := prepareLoader(ctx, j.loader, xfer); err != nil {
			return fmt.Errorf("pre-write SI loader preparation failed; no flash erase/program, automatic reset not attempted: %w", err)
		}

		var identity loaderIdentity

		before, err := readPrewriteBound(ctx, xfer, check, &identity, retryable)
		if err != nil {
			return fmt.Errorf("pre-write SI read failed; no erase/program, automatic reset not attempted: %w", err)
		}

		fmt.Fprintf(messages, "Two %d-byte SI reads match, SHA-256 %x.\n", len(before), sha256.Sum256(before))

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		// The backup is saved even if the contents are unknown. The update is
		// then refused right away, before any confirmation.
		if err := j.save(before); err != nil {
			return checkedRefusal(ctx, check, fmt.Errorf("private SI backup could not be saved and verified: %w", err), false)
		}

		fmt.Fprintf(messages, "Private full SI backup saved and verified: %d bytes, SHA-256 %x.\n", len(before), sha256.Sum256(before))

		if sameStockRestore && verifiedSourceFlash(before, versionSource) {
			return checkedRefusal(ctx, check, errAlreadyFactory, true)
		}

		if !verifiedSourceFlash(before, versionSource) {
			if len(j.reference) == 0 || versionSource != firmware.SI3605 {
				return checkedRefusal(ctx, check, fmt.Errorf("physical flash does not match pinned SHA-256 of exact stock SI %s payload+marker; no writes", firmware.FormatVersion(versionSource)), true)
			}

			if err := validateCompatibleLighting(before, j.reference); err != nil {
				return checkedRefusal(ctx, check, fmt.Errorf("unrecognized SI source, compatibility rejected: %w; no writes", err), true)
			}

			fmt.Fprintln(messages, "Compatible SI 3.6.0.5 lighting-only source validated against exact factory reference; original code/layout/marker unchanged.")
		}

		fmt.Fprintf(messages, "Verified source SI %s (exact factory including a known marker variant, or explicitly validated lighting-only), full backup saved and read back.\n", firmware.FormatVersion(versionSource))
		fmt.Fprintf(messages, "Will program exactly %d bytes from verified SI %s; %d bytes beyond that range will not be written.\n", firmware.SIFlashSize, firmware.FormatVersion(versionTarget), physicalFlashSize-firmware.SIFlashSize)

		if err := j.confirm(j.target); err != nil {
			return checkedRefusal(ctx, check, err, true)
		}

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := confirmBackupStillExact(ctx, xfer, check, &identity, before, retryable); err != nil {
			return fmt.Errorf("post-confirmation SI recheck failed; no flash erase/program, automatic reset not attempted: %w", err)
		}

		fmt.Fprintln(messages, "Reconfirmed unchanged original SI bytes, loader and attachment after approval; proceeding with previously approved exact stock target.")

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		fmt.Fprintln(messages, "Starting native Go SI update; do not disconnect or interrupt.")
		enable(true)

		err = executePlan(ctx, xfer, before, j.payload)

		enable(false)

		if err != nil {
			return fmt.Errorf("SI state uncertain: keep power connected, do not retry automatically: %w", err)
		}

		expected := bytes.Clone(before)
		copy(expected[:firmware.SIFlashSize], j.payload)
		// Every byte is known now: the target, then the tail of the backup.
		if err := compareFlash(ctx, xfer, check, &identity, expected, retryable, postWriteComparison); err != nil {
			return fmt.Errorf("program finished but postflight verification failed; keep power connected, do not retry writes or reset: %w", err)
		}

		fmt.Fprintf(messages, "Native SI %s written and verified byte-for-byte; preserved all bytes outside the stock firmware range. Restart and verify reported SI version.\n", firmware.FormatVersion(versionTarget))

		return nil
	})
	if err != nil && !entered {
		return fmt.Errorf("pre-write SI storage not ready; public RAM loader not established; no flash erase/program, automatic reset not attempted: %w", err)
	}

	return err
}

// validateOptionalSource checks the factory image the user passed as the
// installed version. A version without a factory image takes none.
func validateOptionalSource(path string, source uint16) error {
	v, ok := findVariant(source)
	if !ok {
		return errors.New("unsupported SI source")
	}

	if v.payload == "" {
		if path != "" {
			return fmt.Errorf("no verified SI %s source container; physical backup digest required", firmware.FormatVersion(source))
		}

		return nil
	}

	if path == "" {
		return nil
	}

	src, err := firmware.Read(path)
	if err != nil {
		return err
	}

	if src.Target != firmware.SI || firmware.SIVersion(src) != source {
		return fmt.Errorf("optional source must be exact factory SI %s", firmware.FormatVersion(source))
	}

	payload, err := firmware.SIPayload(src)
	if err != nil {
		return err
	}

	if len(payload) != firmware.SIFlashSize || fmt.Sprintf("%x", sha256.Sum256(payload)) != v.payload {
		return errors.New("source container reconstructed payload hash does not match pinned version")
	}

	return nil
}
