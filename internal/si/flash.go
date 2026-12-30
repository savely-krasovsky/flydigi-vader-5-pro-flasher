package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var errAlreadyFactory = errors.New("SI already exact factory stock; no writes needed")

// deviceAction works with an opened chip. Flash writes are refused until enable
// is called with true, and check fails when the USB attachment has changed.
type deviceAction func(xfer exchange, enable func(bool), check func() error) error

// deviceAccess opens the chip at a USB location for one action.
type deviceAccess func(ctx context.Context, location string, action deviceAction) error

// A typed pre-write refusal is created only after verification of the running
// public loader, two matching canary-prefilled complete reads, and a final
// exact attachment check. It cannot be constructed by a flash-write failure.
type preWriteRefusal struct {
	reason      error
	backupSaved bool
}

func (e *preWriteRefusal) Error() string { return e.reason.Error() }
func (e *preWriteRefusal) Unwrap() error { return e.reason }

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
	sourceVersion uint16 // reported SI bound to the verified original device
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

	sameStockRestore := versionTarget == 0x3605 && versionSource == 0x3605 && len(j.reference) > 0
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

		fmt.Printf("Two %d-byte SI reads match, SHA-256 %x.\n", len(before), sha256.Sum256(before))

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		// Unknown SI content still deserves a full private backup. The source
		// digest gate accepts only exact known physical payloads and no
		// confirmation is offered on refusal.
		if err := j.save(before); err != nil {
			return checkedRefusal(ctx, check, fmt.Errorf("private SI backup could not be saved and verified: %w", err), false)
		}

		fmt.Printf("Private full SI backup saved and verified: %d bytes, SHA-256 %x.\n", len(before), sha256.Sum256(before))

		if sameStockRestore && verifiedSourceFlash(before, versionSource) {
			return checkedRefusal(ctx, check, errAlreadyFactory, true)
		}

		if !verifiedSourceFlash(before, versionSource) {
			if len(j.reference) == 0 || versionSource != 0x3605 {
				return checkedRefusal(ctx, check, fmt.Errorf("physical flash does not match pinned SHA-256 of exact stock SI %s payload+marker; no writes", firmware.FormatVersion(versionSource)), true)
			}

			if err := validateCompatibleLighting(before, j.reference); err != nil {
				return checkedRefusal(ctx, check, fmt.Errorf("unrecognized SI source, compatibility rejected: %w; no writes", err), true)
			}

			fmt.Println("Compatible SI 3.6.0.5 lighting-only source validated against exact factory reference; original code/layout/marker unchanged.")
		}

		fmt.Printf("Verified source SI %s (exact factory including a known marker variant, or explicitly validated lighting-only), full backup saved and read back.\n", firmware.FormatVersion(versionSource))
		fmt.Printf("Will program exactly %d bytes from verified SI %s; %d bytes beyond that range will not be written.\n", firmware.SIFlashSize, firmware.FormatVersion(versionTarget), physicalFlashSize-firmware.SIFlashSize)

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

		fmt.Println("Reconfirmed unchanged original SI bytes, loader and attachment after approval; proceeding with previously approved exact stock target.")

		if err := check(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		fmt.Println("Starting native Go SI update; do not disconnect or interrupt.")
		enable(true)

		err = executePlan(ctx, xfer, before, j.payload)

		enable(false)

		if err != nil {
			return fmt.Errorf("SI state uncertain: keep power connected, do not retry automatically: %w", err)
		}

		expected := bytes.Clone(before)
		copy(expected[:firmware.SIFlashSize], j.payload)
		// All target bytes and preserved tail are known. With write gate
		// disabled, validate every byte against its expected-relative canary;
		// only a transient read transaction may restart, never the program.
		if err := compareFlash(ctx, xfer, check, &identity, expected, retryable, postWriteComparison); err != nil {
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
const physicalSHA256V3518 = "3abeed4c1de957905f9418c49b7b86050cfb49acba24ff468d83c3fce51d2bf9"

// Second physical 3518 variant, observed in a repeated matching read on a
// second-revision controller. All bytes before 0x38fe0 match the canonical
// factory image; exactly 17 of the final 32 bytes differ. In particular the
// six blimit-derived bytes at 0x38ff8..0x38ffd are identical. We do not infer
// the meaning of the remaining marker bytes or allow arbitrary changes there:
// accept only this exact digest for the live source. Keep physicalHash as the
// canonical UFW reconstruction digest so optional source files are still
// checked against the one canonical factory payload.
const physicalSHA256V3518AltMarker = "b4c3b4db69b53de1e52ddce015950606545e37a48dc3243e1b1dee07181d5297"

// Verified two matching physical reads with SI 3.5.1.7 header and OEM DLL marker.
// No canonical source UFW available; this digest binds the exact observed prefix
// only, not future variants. SI 3.5.1.7 is not a supported target.
const physicalSHA256V3517 = "850fc014cd0ac23f5d2c3809ddbaa24cfeadfc1cffbc931f7fada4cf0b6bbcd8"

const physicalSHA256V3605 = "461c04faa6af7949373db25ffbf329e8b45143c6dad10d4cca7bdb1e0a953380"

// 3.5.1.7 is a source only. A backup for a 3.6.0.5 upgrade can therefore
// contain either of two versions, even when the previous device is offline.
func stockSources(target uint16) []uint16 {
	switch target {
	case 0x3518:
		return []uint16{0x3605}
	case 0x3605:
		return []uint16{0x3517, 0x3518}
	}

	return nil
}

func normalSourceAllowed(source, target uint16) bool {
	return slices.Contains(stockSources(target), source)
}

func physicalHash(v uint16) string {
	switch v {
	case 0x3518:
		return physicalSHA256V3518
	case 0x3605:
		return physicalSHA256V3605
	}

	return ""
}

func verifiedSourceFlash(before []byte, source uint16) bool {
	return len(before) == physicalFlashSize &&
		verifiedSourceDigest(fmt.Sprintf("%x", sha256.Sum256(before[:firmware.SIFlashSize])), source)
}

func verifiedSourceDigest(digest string, source uint16) bool {
	canonical := physicalHash(source)

	return (source == 0x3517 && digest == physicalSHA256V3517) || (canonical != "" && (digest == canonical ||
		(source == 0x3518 && digest == physicalSHA256V3518AltMarker)))
}

func validateOptionalSource(path string, source uint16) error {
	if source == 0x3517 {
		if path != "" {
			return errors.New("no verified SI 3.5.1.7 source container; physical backup digest required")
		}

		return nil
	}

	if physicalHash(source) == "" {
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

	if len(payload) != firmware.SIFlashSize || fmt.Sprintf("%x", sha256.Sum256(payload)) != physicalHash(source) {
		return errors.New("source container reconstructed payload hash does not match pinned version")
	}

	return nil
}
