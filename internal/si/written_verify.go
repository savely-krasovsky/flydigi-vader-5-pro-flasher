package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// expectedWrittenStock is the flash an update to target leaves behind: the
// factory payload followed by the tail of the backup taken before it. The
// backup must have the SHA-256 that was printed when it was saved.
func expectedWrittenStock(target *firmware.Image, before []byte, backupSHA string) ([]byte, error) {
	expectedHash, err := hex.DecodeString(backupSHA)
	if err != nil || len(expectedHash) != sha256.Size || len(before) != physicalFlashSize {
		return nil, errors.New("exact full prior SI backup and its recorded SHA-256 required")
	}

	got := sha256.Sum256(before)
	if !bytes.Equal(got[:], expectedHash) {
		return nil, errors.New("prior SI backup SHA-256 differs from recorded value")
	}

	if target == nil || target.Target != firmware.SI || !verifiedStockSourceForTarget(before, firmware.SIVersion(target)) {
		return nil, errors.New("prior SI backup must match a known factory source for this target")
	}

	prefix, err := firmware.SIPayload(target)
	if err != nil {
		return nil, err
	}

	out := bytes.Clone(before)
	copy(out, prefix)

	return out, nil
}

func verifiedStockSourceForTarget(before []byte, target uint16) bool {
	for _, source := range stockSources(target) {
		if verifiedSourceFlash(before, source) {
			return true
		}
	}

	return false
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
			return fmt.Errorf("already running public loader could not be verified (no RAM upload/jump attempted): %w", err)
		}

		return compareFlash(ctx, readOnly, check, &identity, expected, retryable, postWriteComparison)
	})
	if err != nil {
		return fmt.Errorf("post-write verification not established; no flash mutation or reset issued by verification; keep power connected, do not retry writes: %w", err)
	}

	fmt.Fprintf(messages, "SI_WRITTEN_READ_ONLY_VERIFIED bytes=%d sha256=%x; exact factory target and unchanged prior tail. No RAM reload, erase/program or reset performed. Verify original normal board after separately authorized guarded restart.\n", len(expected), sha256.Sum256(expected))

	return nil
}

// VerifyWritten compares the flash with the target image and an earlier backup.
func VerifyWritten(ctx context.Context, location, targetPath, backupPath, backupSHA string) error {
	target, err := firmware.Read(targetPath)
	if err != nil {
		return err
	}

	before, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}

	expected, err := expectedWrittenStock(target, before, backupSHA)
	if err != nil {
		return err
	}

	if err = preflightEntry(); err != nil {
		return err
	}

	if err = device.EnsureIdle(); err != nil {
		return err
	}

	return verifyWrittenWith(ctx, location, expected, withDevice, retryablePrewriteRead)
}
