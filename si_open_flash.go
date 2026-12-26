package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var errSIAlreadyFactory = errors.New("SI already exact factory stock; no writes needed")

type siDeviceAccess func(context.Context, string, func(siExchange, func(bool), func() error) error) error

// A typed pre-write refusal is created only after verification of the running
// public loader, two matching canary-prefilled complete reads, and a final
// exact attachment check. It cannot be constructed by a flash-write failure.
type siPreWriteRefusal struct {
	reason      error
	backupSaved bool
}

func (e *siPreWriteRefusal) Error() string { return e.reason.Error() }
func (e *siPreWriteRefusal) Unwrap() error { return e.reason }

func checkedSIPreWriteRefusal(ctx context.Context, check func() error, reason error, backupSaved bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%v; cancelled; no flash erase/program, automatic reset not attempted: %w", reason, err)
	}

	if err := check(); err != nil {
		return fmt.Errorf("%v; BR23 attachment verification failed; no flash erase/program, automatic reset not attempted: %w", reason, err)
	}

	return &siPreWriteRefusal{reason: reason, backupSaved: backupSaved}
}

// Inputs were verified and the exclusive backup destination was reserved
// before entering BR23. No source/target file is reopened after entry.
func flashSIOpenPrepared(ctx context.Context, location string, blob []byte, target *firmware.Image, targetPayload, reference []byte, save func([]byte) error, confirmation func(*firmware.Image) error, access siDeviceAccess) error {
	return flashSIOpenPreparedWithRetry(ctx, location, blob, target, targetPayload, reference, save, confirmation, access, siRetryablePrewriteRead)
}
func flashSIOpenPreparedWithRetry(ctx context.Context, location string, blob []byte, target *firmware.Image, targetPayload, reference []byte, save func([]byte) error, confirmation func(*firmware.Image) error, access siDeviceAccess, retryable func(error) bool) error {
	versionTarget := firmware.SIVersion(target)
	versionSource := siOppositeVersion(versionTarget)

	sameStockRestore := versionTarget == 0x3605 && len(reference) > 0
	if sameStockRestore {
		versionSource = 0x3605
	}

	entered := false

	err := access(ctx, location, func(xfer siExchange, enable func(bool), check func() error) error {
		entered = true

		if err := prepareSIOpenLoader(ctx, blob, xfer); err != nil {
			return fmt.Errorf("pre-write SI loader preparation failed; no flash erase/program, automatic reset not attempted: %w", err)
		}

		var loaderIdentity siRunningLoaderIdentity

		before, err := readSIOpenPrewriteBound(ctx, xfer, check, &loaderIdentity, retryable)
		if err != nil {
			return fmt.Errorf("pre-write SI read failed; no erase/program, automatic reset not attempted: %w", err)
		}

		fmt.Printf("Two %d-byte SI reads match, SHA-256 %x.\n", len(before), sha256.Sum256(before))

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		// Unknown SI content still deserves a full private backup. The source
		// digest gate is unchanged and no confirmation is offered on refusal.
		if err := save(before); err != nil {
			return checkedSIPreWriteRefusal(ctx, check, fmt.Errorf("private SI backup could not be saved and verified: %w", err), false)
		}

		fmt.Printf("Private full SI backup saved and verified: %d bytes, SHA-256 %x.\n", len(before), sha256.Sum256(before))

		if sameStockRestore && verifiedSISourceFlash(before, versionSource) {
			return checkedSIPreWriteRefusal(ctx, check, errSIAlreadyFactory, true)
		}

		if !verifiedSISourceFlash(before, versionSource) {
			if len(reference) == 0 || versionSource != 0x3605 {
				return checkedSIPreWriteRefusal(ctx, check, fmt.Errorf("physical flash does not match pinned SHA-256 of exact stock SI %s payload+marker; no writes", firmware.FormatVersion(versionSource)), true)
			}

			if err := validateSI3605CompatibleLighting(before, reference); err != nil {
				return checkedSIPreWriteRefusal(ctx, check, fmt.Errorf("unrecognized SI source, compatibility rejected: %w; no writes", err), true)
			}

			fmt.Println("Compatible SI 3.6.0.5 lighting-only source validated against exact factory reference; original code/layout/marker unchanged.")
		}

		fmt.Printf("Verified source SI %s (exact factory or explicitly validated lighting-only), full backup saved and read back.\n", firmware.FormatVersion(versionSource))
		fmt.Printf("Will program exactly %d bytes from verified SI %s; %d bytes beyond that range will not be written.\n", firmware.SIFlashSize, firmware.FormatVersion(versionTarget), siPhysicalFlashSize-firmware.SIFlashSize)

		if err := confirmation(target); err != nil {
			return checkedSIPreWriteRefusal(ctx, check, err, true)
		}

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := confirmSIOpenBackupStillExact(ctx, xfer, check, &loaderIdentity, before, retryable); err != nil {
			return fmt.Errorf("post-confirmation SI recheck failed; no flash erase/program, automatic reset not attempted: %w", err)
		}

		fmt.Println("Reconfirmed unchanged original SI bytes, loader and attachment after approval; proceeding with previously approved exact stock target.")

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		fmt.Println("Starting native Go SI update; do not disconnect or interrupt.")
		enable(true)

		err = executeSIOpenPlan(ctx, xfer, before, targetPayload)

		enable(false)

		if err != nil {
			return fmt.Errorf("SI state uncertain: keep power connected, do not retry automatically: %w", err)
		}

		expected := bytes.Clone(before)
		copy(expected[:firmware.SIFlashSize], targetPayload)
		// All target bytes and preserved tail are known. With write gate
		// disabled, validate every byte against its expected-relative canary;
		// only a transient read transaction may restart, never the program.
		if err := compareSIOpenExact(ctx, xfer, check, &loaderIdentity, expected, retryable, "post-write SI verification read", "SI post-write bytes differ from exact stock target or saved prior tail", "SI post-write exact verification"); err != nil {
			return fmt.Errorf("program finished but postflight verification failed; keep power connected, do not retry writes or reset: %w", err)
		}

		fmt.Printf("Native SI %s written and verified byte-for-byte; preserved all bytes outside the stock firmware range. Restart and verify reported SI version.\n", firmware.FormatVersion(versionTarget))

		return nil
	})
	if err != nil && !entered {
		return fmt.Errorf("pre-write SI storage not ready; public RAM loader not established; no flash erase/program, automatic reset not attempted: %w", err)
	}

	return err
}

// The digest is independently computed from the exact whitelisted UFW's
// reconstructed physical payload (including its factory marker) and matched
// byte-for-byte against the saved real 3518 readback. The remaining 290816
// bytes are not part of this known image and are backed up/preserved unchanged.
const si3518PhysicalSHA256 = "3abeed4c1de957905f9418c49b7b86050cfb49acba24ff468d83c3fce51d2bf9"

const si3605PhysicalSHA256 = "461c04faa6af7949373db25ffbf329e8b45143c6dad10d4cca7bdb1e0a953380"

func siOppositeVersion(v uint16) uint16 {
	switch v {
	case 0x3518:
		return 0x3605
	case 0x3605:
		return 0x3518
	}

	return 0
}

func siPhysicalHash(v uint16) string {
	switch v {
	case 0x3518:
		return si3518PhysicalSHA256
	case 0x3605:
		return si3605PhysicalSHA256
	}

	return ""
}

func verifiedSISourceFlash(before []byte, source uint16) bool {
	return len(before) == siPhysicalFlashSize && siPhysicalHash(source) != "" && fmt.Sprintf("%x", sha256.Sum256(before[:firmware.SIFlashSize])) == siPhysicalHash(source)
}

func validateOptionalSISource(path string, source uint16) error {
	if siPhysicalHash(source) == "" {
		return errors.New("unsupported SI source")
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

	if len(payload) != firmware.SIFlashSize || fmt.Sprintf("%x", sha256.Sum256(payload)) != siPhysicalHash(source) {
		return errors.New("source container reconstructed payload hash does not match pinned version")
	}

	return nil
}
