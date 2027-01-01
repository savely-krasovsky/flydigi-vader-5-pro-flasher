package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var errAlreadyFactory = errors.New("the flash already holds the target SI; nothing to write")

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
		return fmt.Errorf("%v; cancelled; nothing was written to flash, no restart was requested: %w", reason, err)
	}

	if err := check(); err != nil {
		return fmt.Errorf(
			"%v; the SI chip was reconnected; nothing was written to flash, no restart was requested: %w",
			reason,
			err,
		)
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

	// dev is the developer write to a chip that is already in BR23 mode. The
	// installed firmware is saved but not judged, and the target may be a
	// custom image, for which targetName stands in for the version.
	dev        bool
	targetName string
}

// name is what the messages call the target.
func (j flashJob) name() string {
	if j.targetName != "" {
		return j.targetName
	}

	return firmware.FormatVersion(firmware.SIVersion(j.target))
}

// run backs up, confirms, writes and verifies. Only a read that fails with a
// retryable error is repeated, never a write.
func (j flashJob) run(ctx context.Context, location string, access deviceAccess, retryable func(error) bool) error {
	versionTarget := firmware.SIVersion(j.target)
	versionSource := j.sourceVersion

	sameStockRestore := versionTarget == firmware.SI3605 && versionSource == firmware.SI3605 && len(j.reference) > 0
	if j.dev {
		sameStockRestore = false
	} else if !normalSourceAllowed(versionSource, versionTarget) && !sameStockRestore {
		return errors.New("unsupported pair of SI source and target")
	}

	entered := false

	err := access(ctx, location, func(xfer exchange, enable func(bool), check func() error) error {
		entered = true

		if err := prepareLoader(ctx, j.loader, xfer); err != nil {
			return fmt.Errorf(
				"the SI loader did not start; nothing was written to flash, no restart was requested: %w",
				err,
			)
		}

		var identity loaderIdentity

		before, err := readPrewriteBound(ctx, xfer, check, &identity, retryable)
		if err != nil {
			return fmt.Errorf(
				"the SI read before writing failed; nothing was written to flash, no restart was requested: %w",
				err,
			)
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
			return checkedRefusal(ctx, check, fmt.Errorf("the SI backup could not be saved: %w", err), false)
		}

		fmt.Fprintf(
			messages,
			"SI backup saved and read back: %d bytes, SHA-256 %x.\n",
			len(before),
			sha256.Sum256(before),
		)

		if sameStockRestore && verifiedSourceFlash(before, versionSource) {
			return checkedRefusal(ctx, check, errAlreadyFactory, true)
		}

		switch {
		case j.dev:
			if bytes.Equal(before[:firmware.SIFlashSize], j.payload) {
				return checkedRefusal(ctx, check, errAlreadyFactory, true)
			}

			fmt.Fprintf(
				messages,
				"Developer mode: the installed SI is not checked. Its first %d bytes have SHA-256 %x.\n",
				firmware.SIFlashSize,
				sha256.Sum256(before[:firmware.SIFlashSize]),
			)
		case !verifiedSourceFlash(before, versionSource):
			if len(j.reference) == 0 || versionSource != firmware.SI3605 {
				return checkedRefusal(ctx, check, fmt.Errorf(
					"the flash does not hold factory SI %s; nothing was written",
					firmware.FormatVersion(versionSource),
				), true)
			}

			if err := validateCompatibleLighting(before, j.reference); err != nil {
				return checkedRefusal(ctx, check, fmt.Errorf(
					"the flash holds an unknown SI: %w; nothing was written",
					err,
				), true)
			}

			fmt.Fprintln(messages, "The flash holds SI 3.6.0.5 with changed lighting colors only.")
		}

		if !j.dev {
			fmt.Fprintf(messages, "Installed SI %s recognized, full backup saved.\n", firmware.FormatVersion(versionSource))
		}

		fmt.Fprintf(
			messages,
			"About to write %d bytes of SI %s. The other %d bytes of flash stay as they are.\n",
			firmware.SIFlashSize,
			j.name(),
			physicalFlashSize-firmware.SIFlashSize,
		)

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
			return fmt.Errorf(
				"the SI read after the confirmation failed; nothing was written to flash, no restart was requested: %w",
				err,
			)
		}

		fmt.Fprintln(messages, "The flash is unchanged since the backup.")

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		fmt.Fprintln(messages, "Writing SI. Do not disconnect or interrupt.")
		enable(true)

		err = executePlan(ctx, xfer, before, j.payload)

		enable(false)

		if err != nil {
			return fmt.Errorf(
				"the SI write failed and the flash may be partly written; keep the controller powered and do not retry: %w",
				err,
			)
		}

		expected := bytes.Clone(before)
		copy(expected[:firmware.SIFlashSize], j.payload)
		// Every byte is known now: the target, then the tail of the backup.
		if err := compareFlash(ctx, xfer, check, &identity, expected, retryable, postWriteComparison); err != nil {
			return fmt.Errorf(
				"SI was written but could not be verified; keep the controller powered, do not retry and do not restart: %w",
				err,
			)
		}

		fmt.Fprintf(
			messages,
			"SI %s written and verified byte for byte. The rest of the flash is unchanged.\n",
			j.name(),
		)

		return nil
	})
	if err != nil && !entered {
		return fmt.Errorf(
			"the SI chip could not be opened; nothing was written to flash, no restart was requested: %w",
			err,
		)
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
			return fmt.Errorf("there is no factory image of SI %s to pass as --source", firmware.FormatVersion(source))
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
		return fmt.Errorf("--source must be the factory image of SI %s", firmware.FormatVersion(source))
	}

	payload, err := firmware.SIPayload(src)
	if err != nil {
		return err
	}

	if len(payload) != firmware.SIFlashSize || fmt.Sprintf("%x", sha256.Sum256(payload)) != v.payload {
		return errors.New("--source is not the known factory image of this version")
	}

	return nil
}
