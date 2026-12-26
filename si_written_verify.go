package main

import (
	"bytes"
	"context"
	"crypto/sha256"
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
func siExpectedWrittenStock(target *firmware.Image, before []byte, backupSHA string) ([]byte, error) {
	expectedHash, err := hex.DecodeString(backupSHA)
	if err != nil || len(expectedHash) != sha256.Size || len(before) != siPhysicalFlashSize {
		return nil, errors.New("exact full prior SI backup and its recorded SHA-256 required")
	}

	got := sha256.Sum256(before)
	if !bytes.Equal(got[:], expectedHash) {
		return nil, errors.New("prior SI backup SHA-256 differs from recorded value")
	}

	if target == nil || target.Target != firmware.SI || !verifiedSISourceFlash(before, siOppositeVersion(firmware.SIVersion(target))) {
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

// No loader blob, RAM write/jump, enable-write callback invocation or reset.
// Only the already-running NOR/buffer replies, exact USB interface binding,
// and expected 512KiB read-only byte comparison. Original normal UID is not
// present in BR23; verify it after a separately authorized guarded restart.
func verifySIWrittenWith(ctx context.Context, location string, expected []byte, access siDeviceAccess, retryable func(error) bool) error {
	if location == "" || len(expected) != siPhysicalFlashSize {
		return errors.New("exact original USB location and full expected bytes required")
	}

	err := access(ctx, location, func(xfer siExchange, _ func(bool), check func() error) error {
		// Strict allowlist wrapper prevents accidental RAM/reset/flash opcodes,
		// even if future shared helper code changes.
		readOnly := func(ctx context.Context, out bool, c [16]byte, data []byte) error {
			if out || (!bytes.Equal(c[:2], []byte{0xfc, 0x0a}) && !bytes.Equal(c[:2], []byte{0xfc, 0x14}) && !bytes.Equal(c[:2], []byte{0xfd, 0x05})) {
				return errors.New("read-only verification blocked a non-query operation")
			}

			return xfer(ctx, out, c, data)
		}

		var identity siRunningLoaderIdentity
		if err := verifySILoaderBinding(ctx, readOnly, check, &identity); err != nil {
			return fmt.Errorf("already running public loader could not be verified (no RAM upload/jump attempted): %w", err)
		}

		return compareSIOpenExact(ctx, readOnly, check, &identity, expected, retryable, "post-write SI verification read", "SI post-write bytes differ from exact stock target or saved prior tail", "SI post-write exact verification")
	})
	if err != nil {
		return fmt.Errorf("post-write verification not established; no flash mutation or reset issued by verification; keep power connected, do not retry writes: %w", err)
	}

	fmt.Printf("SI_WRITTEN_READ_ONLY_VERIFIED bytes=%d sha256=%x; exact factory target and unchanged prior tail. No RAM reload, erase/program or reset performed. Verify original normal board after separately authorized guarded restart.\n", len(expected), sha256.Sum256(expected))

	return nil
}

func verifySIWritten(ctx context.Context, location, targetPath, backupPath, backupSHA string) error {
	target, err := firmware.Read(targetPath)
	if err != nil {
		return err
	}

	before, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}

	expected, err := siExpectedWrittenStock(target, before, backupSHA)
	if err != nil {
		return err
	}

	if err = preflightSINormalEntry(); err != nil {
		return err
	}

	if err = device.EnsureIdle(); err != nil {
		return err
	}

	return verifySIWrittenWith(ctx, location, expected, withSIOpenDevice, siRetryablePrewriteRead)
}
