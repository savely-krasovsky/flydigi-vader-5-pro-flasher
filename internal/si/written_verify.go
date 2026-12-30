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

// Only the audited stock-to-opposite-stock case for independent verification.
// A prior backup is supplied with its exact recorded SHA-256, which must
// match the complete private file. The untouched tail comes from that backup
// and the expected prefix comes from the exact whitelisted factory target.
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
		return nil, errors.New("prior source backup prefix is not exact opposite factory SI for this target")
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
	for _, source := range []uint16{0x3517, 0x3518, 0x3605} {
		if normalSourceAllowed(source, target) && verifiedSourceFlash(before, source) {
			return true
		}
	}

	return false
}

// No loader blob, RAM write/jump, enable-write callback invocation or reset.
// Only the already-running NOR/buffer replies, exact USB interface binding,
// and expected 512KiB read-only byte comparison. Original normal UID is not
// present in BR23; verify it after a separately authorized guarded restart.
func verifyWrittenWith(ctx context.Context, location string, expected []byte, access deviceAccess, retryable func(error) bool) error {
	if location == "" || len(expected) != physicalFlashSize {
		return errors.New("exact original USB location and full expected bytes required")
	}

	err := access(ctx, location, func(xfer exchange, _ func(bool), check func() error) error {
		// Strict allowlist wrapper prevents accidental RAM/reset/flash opcodes,
		// even if future shared helper code changes.
		readOnly := func(ctx context.Context, out bool, c [16]byte, data []byte) error {
			op := binary.BigEndian.Uint16(c[:2])
			if out || op != 0xfc0a && op != 0xfc14 && op != 0xfd05 {
				return errors.New("read-only verification blocked a non-query operation")
			}

			return xfer(ctx, out, c, data)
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

	fmt.Printf("SI_WRITTEN_READ_ONLY_VERIFIED bytes=%d sha256=%x; exact factory target and unchanged prior tail. No RAM reload, erase/program or reset performed. Verify original normal board after separately authorized guarded restart.\n", len(expected), sha256.Sum256(expected))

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
