package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"runtime"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/br23loader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// loaderBlob is the loader every operation starts.
var loaderBlob = br23loader.Blob

var (
	errAlreadyFactory = errors.New("the flash already holds this image; nothing to write")
	// errBackupOnly ends a job that was asked for the backup alone.
	errBackupOnly = errors.New("backup only")
)

// nothingToWrite tells whether a job ended without writing because there was
// nothing to do, which is a success.
func nothingToWrite(err error) bool {
	return errors.Is(err, errAlreadyFactory) || errors.Is(err, errBackupOnly)
}

// deviceAction works with an opened chip. Flash writes are refused until enable
// is called with true, and check fails when the USB attachment has changed.
type deviceAction func(xfer exchange, enable func(bool), check func() error) error

// deviceAccess opens the chip at a USB location for one action.
type deviceAccess func(ctx context.Context, location string, action deviceAction) error

// preWriteRefusal is a job that stopped before the first erase, with the
// loader verified and the chip still attached. The firmware can then be
// started again safely. A failure during or after writing never has this type.
type preWriteRefusal struct {
	reason      error
	backupSaved bool
}

func (e *preWriteRefusal) Error() string { return e.reason.Error() }
func (e *preWriteRefusal) Unwrap() error { return e.reason }

// checkedRefusal turns reason into a preWriteRefusal if the chip is still
// attached and the job was not cancelled.
func checkedRefusal(ctx context.Context, check func() error, reason error, backupSaved bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%v; cancelled: %w", reason, err)
	}

	if err := check(); err != nil {
		return fmt.Errorf("%v; the SI chip was reconnected: %w", reason, err)
	}

	return &preWriteRefusal{reason: reason, backupSaved: backupSaved}
}

// flashJob is what happens while the chip is in loader mode: the loader is
// started, the whole flash is read twice and saved, and the target is written
// and compared. Without a target it ends after the backup.
type flashJob struct {
	loader []byte
	// running tells that the loader may run already.
	running bool
	target  *target
	save    func([]byte) error

	// written is set before the first erase.
	written bool
}

// run does the job. Only a read that fails with a retryable error is
// repeated, never a write.
func (j *flashJob) run(ctx context.Context, location string, access deviceAccess, retryable func(error) bool) error {
	entered := false

	err := access(ctx, location, func(xfer exchange, enable func(bool), check func() error) error {
		entered = true

		if err := startLoader(ctx, j.loader, xfer, j.running); err != nil {
			return fmt.Errorf("the SI loader did not start: %w", err)
		}

		var identity loaderIdentity

		before, err := readPrewriteBound(ctx, xfer, check, &identity, retryable)
		if err != nil {
			return fmt.Errorf("the SI read failed: %w", err)
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		// The backup is saved whatever the flash holds.
		if err := j.save(before); err != nil {
			return checkedRefusal(ctx, check, fmt.Errorf("the SI backup could not be saved: %w", err), false)
		}

		fmt.Fprintf(
			messages,
			"Two full reads match. Backup saved and read back: %d bytes, SHA-256 %x.\nThe flash holds %s.\n",
			len(before),
			sha256.Sum256(before),
			describeFlash(before[:firmware.SIFlashSize]),
		)

		if j.target == nil {
			return checkedRefusal(ctx, check, errBackupOnly, true)
		}

		payload, err := j.target.payloadFor(before)
		if err != nil {
			return checkedRefusal(ctx, check, err, true)
		}

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		fmt.Fprintf(
			messages,
			"About to write %d bytes of %s. The other %d bytes of flash stay as they are. Do not disconnect or interrupt.\n",
			len(payload),
			j.target.name(),
			physicalFlashSize-len(payload),
		)

		j.written = true

		enable(true)

		err = executePlan(ctx, xfer, before, payload)

		enable(false)

		if err != nil {
			return fmt.Errorf(
				"the SI write failed and the flash may be partly written; keep the controller powered and do not retry: %w",
				err,
			)
		}

		expected := bytes.Clone(before)
		copy(expected, payload)
		// Every byte is known now: the target, then the tail of the backup.
		if err := compareFlash(ctx, xfer, check, &identity, expected, retryable, postWriteComparison); err != nil {
			return fmt.Errorf(
				"SI was written but could not be verified; keep the controller powered, do not retry and do not restart: %w",
				err,
			)
		}

		fmt.Fprintf(messages, "Written and verified byte for byte: %s.\n", j.target.name())

		return nil
	})
	if err != nil && !entered {
		return fmt.Errorf("the SI chip could not be opened: %w", err)
	}

	return err
}

// FlashOptions are the inputs of Flash.
type FlashOptions struct {
	Image  *firmware.Image // factory UFW or custom application
	Backup string          // new file for the full flash; empty picks a name
	// Confirm is asked before the chip leaves its normal mode.
	Confirm func(*firmware.Image) error
}

func supported() error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("SI access needs Linux or Windows")
	}

	return preflightEntry()
}

// Flash writes a factory image or a custom application to the SI chip of the
// wired controller. It asks for confirmation, switches the chip to loader
// mode, saves its flash, writes, compares, starts the firmware and waits for
// the controller. The USB lock is held all the way.
func Flash(ctx context.Context, opts FlashOptions) error {
	if err := supported(); err != nil {
		return err
	}

	t, err := newTarget(opts.Image)
	if err != nil {
		return err
	}

	dest, err := prepareBackupDestination(backupName(opts.Backup))
	if err != nil {
		return err
	}
	defer dest.close()

	return flash(ctx, t, dest.save, opts.Confirm, realChip)
}

func flash(ctx context.Context, t *target, save func([]byte) error, confirm func(*firmware.Image) error, ops chipOps) error {
	c, err := findChip(ctx, ops)
	if err != nil {
		return err
	}
	defer c.close()

	if t.app != nil {
		out.Warn(
			messages,
			"this is a custom SI application. The running application is what lets the flasher in, "+
				"so one that does not start cannot be replaced over USB.",
		)
	}

	// The confirmation comes first: once the chip is in loader mode Main
	// waits for it for two minutes only.
	if err = confirm(t.image); err != nil {
		return err
	}

	if err = c.enter(ctx); err != nil {
		return err
	}

	job := flashJob{loader: loaderBlob, running: c.running, target: t, save: save}
	err = job.run(ctx, c.location, ops.access, retryablePrewriteRead)

	return c.finish(ctx, err, job.written, t.version)
}
