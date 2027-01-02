package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// expectedWritten is the flash that writing t over the backup leaves behind:
// the image, then the tail of the backup.
func expectedWritten(t *target, before []byte) ([]byte, error) {
	payload, err := t.payloadFor(before)
	if err != nil {
		return nil, fmt.Errorf("the backup is not one this image was written over: %w", err)
	}

	out := bytes.Clone(before)
	copy(out, payload)

	return out, nil
}

// verifyWrittenWith compares the flash with expected through a loader that
// is already running. It uploads nothing, writes nothing and does not restart
// the chip.
func verifyWrittenWith(
	ctx context.Context,
	location string,
	expected []byte,
	access deviceAccess,
	retryable func(error) bool,
) error {
	if location == "" || len(expected) != physicalFlashSize {
		return errors.New("exact original USB location and full expected bytes required")
	}

	err := access(ctx, location, func(xfer exchange, _ func(bool), check func() error) error {
		// Only the two queries and the flash read get through.
		readOnly := func(ctx context.Context, out bool, cdb [16]byte, data []byte) error {
			op := binary.BigEndian.Uint16(cdb[:2])
			if out || op != opNORIdentity && op != opBufferSize && op != opFlashRead {
				return errors.New("read-only verification blocked a non-query operation")
			}

			return xfer(ctx, out, cdb, data)
		}

		var identity loaderIdentity
		if err := verifyLoaderBinding(ctx, readOnly, check, &identity); err != nil {
			return fmt.Errorf("the running loader could not be checked: %w", err)
		}

		return compareFlash(ctx, readOnly, check, &identity, expected, retryable, postWriteComparison)
	})
	if err != nil {
		return fmt.Errorf(
			"the written SI could not be verified; the check itself wrote nothing; keep the controller powered and do not retry: %w",
			err,
		)
	}

	out.Done(
		messages,
		"the flash holds the image and the tail of the backup, %d bytes, SHA-256 %x. The chip was not restarted.",
		len(expected),
		sha256.Sum256(expected),
	)

	return nil
}

// VerifyWritten compares the flash of a chip whose loader still runs with
// the image and the backup taken before it was written.
func VerifyWritten(ctx context.Context, imagePath, backupPath string) error {
	t, err := readTarget(imagePath)
	if err != nil {
		return err
	}

	before, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}

	expected, err := expectedWritten(t, before)
	if err != nil {
		return err
	}

	if err = supported(); err != nil {
		return err
	}

	if err = device.EnsureIdle(); err != nil {
		return err
	}

	location, err := LoaderPort()
	if err != nil {
		return err
	}

	return verifyWrittenWith(ctx, location, expected, withDevice, retryablePrewriteRead)
}
