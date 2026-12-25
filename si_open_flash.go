package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
)

type siDeviceAccess func(context.Context, string, func(siReadOnlyExchange, func(bool), func() error) error) error

func flashSIOpenWith(ctx context.Context, location, loaderPath, sourcePath, targetPath, backupPath string, access siDeviceAccess) error {
	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(blob); err != nil {
		return err
	}

	source, err := readImage(sourcePath)
	if err != nil {
		return err
	}

	target, err := readImage(targetPath)
	if err != nil {
		return err
	}

	if source.target != siChip || target.target != siChip || siVersion(source) != 0x3518 || siVersion(target) != 0x3605 {
		return errors.New("native physical writes currently restricted to exact factory 3518 -> 3605")
	}

	sourcePayload, err := siFactoryPayload(source)
	if err != nil {
		return err
	}

	targetPayload, err := siFactoryPayload(target)
	if err != nil {
		return err
	}

	if _, err := os.Lstat(backupPath); !os.IsNotExist(err) {
		return errors.New("backup destination already exists or could not be checked")
	}

	if err := ensureIdle(); err != nil {
		return err
	}

	return access(ctx, location, func(xfer siReadOnlyExchange, enable func(bool), check func() error) error {
		before, err := readSIPhysicalFlash(ctx, blob, xfer)
		if err != nil {
			return err
		}

		if !bytes.Equal(before[:siFlashSize], sourcePayload) {
			return errors.New("physical flash does not exactly match approved source UFW+marker; no writes")
		}

		if err := saveSIRead(backupPath, before); err != nil {
			return err
		}

		backup, err := os.ReadFile(backupPath)
		if err != nil || !bytes.Equal(backup, before) {
			return errors.New("backup verification failed; no writes")
		}

		fmt.Println("Verified source SI 3.5.1.8, full backup saved and read back.")
		fmt.Printf("Will program exactly %d bytes from verified SI 3.6.0.5; %d bytes beyond that range will not be written.\n", siFlashSize, siPhysicalFlashSize-siFlashSize)

		if err := confirm(target); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}
		// Recheck source immediately before the first erase, not only before
		// the interactive prompt.
		current, err := readSIOpenFlash(ctx, xfer)
		if err != nil || !bytes.Equal(current, before) {
			return errors.New("SI changed after confirmation; no writes")
		}

		fmt.Println("Starting native Go SI update; do not disconnect or interrupt.")

		enable(true)

		err = executeSIOpenPlan(ctx, xfer, before, targetPayload)

		enable(false)

		if err != nil {
			return fmt.Errorf("SI state uncertain: keep power connected, do not retry automatically: %w", err)
		}

		after, err := readSIOpenFlash(ctx, xfer)
		if err != nil {
			return fmt.Errorf("program finished but postflight read failed; keep power connected: %w", err)
		}

		if !bytes.Equal(after[:siFlashSize], targetPayload) || !bytes.Equal(after[siFlashSize:], before[siFlashSize:]) {
			return errors.New("native SI final readback mismatch; keep power connected and do not retry")
		}

		fmt.Println("Native SI 3605 written and verified byte-for-byte; preserved all bytes outside the stock firmware range. Restart controller and verify reported SI version before Main update.")

		return nil
	})
}
