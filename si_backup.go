package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// A read-only backup uses only verified normal entry combinations. Current
// GPA6 frame was independently physically tested on Main 7.2.2.8/SI 3.6.0.5
// via the same isolated Linux port. The Windows transport is cross-tested only.
func validateSIBackupIdentity(a attachment, id identity) error {
	legacy := id.main == 0x7154 && siPhysicalHash(id.si) != ""

	current := id.main == 0x7228 && id.si == 0x3605
	if a.location == "" || a.kind != firmware.RF || id.version != 0x1048 || (!legacy && !current) {
		return fmt.Errorf("SI backup requires wired F5 with RF 1.0.4.8, Main 7.1.5.4 with SI 3.5.1.8/3.6.0.5, or Main 7.2.2.8 with SI 3.6.0.5; got %s/%s/%s", firmware.FormatVersion(id.main), firmware.FormatVersion(id.si), firmware.FormatVersion(id.version))
	}

	return nil
}

// A backup does not change any component. Reported SI, board UID, Main/RF,
// active RF CRC and port must all be identical after RUN_APP.
func verifySIBackupReturn(before, after attachment, old, id identity) error {
	if before.location != after.location || before.kind != firmware.RF || after.kind != firmware.RF || old != id {
		return errors.New("returned port, board identity, firmware version or RF CRC changed after SI backup")
	}

	return nil
}

func waitSIBackupReturn(ctx context.Context, before attachment, old identity) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var last error

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("normal return verification cancelled: %w", err)
		}

		a, err := discover()
		if err == nil && a.location == before.location && a.kind == firmware.RF {
			s, err := openDevice(a)
			if err == nil {
				id, err := probe(ctx, s)
				s.close()

				if err == nil {
					if id.uid != old.uid {
						return errors.New("different board returned; stop")
					}

					if err = verifySIBackupReturn(before, a, old, id); err == nil {
						fmt.Printf("Original controller returned at %s: Main %s, SI %s, RF %s, CRC %08x unchanged.\n", a.location, firmware.FormatVersion(id.main), firmware.FormatVersion(id.si), firmware.FormatVersion(id.version), id.crc)
						return nil
					}
				}

				last = err
			} else {
				last = err
			}
		} else {
			last = err
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("could not verify original controller after backup reset: %w (last check: %v)", ctx.Err(), last)
		case <-time.After(time.Second):
		}
	}
}

// Reserve a private temporary file before entering BR23. Publishing uses a
// same-directory hard link, atomic and exclusive even if the output name is
// created between preflight and commit. No overwrite or partial final file.
// On Windows the temporary/output ACL inherits the caller's private directory.
// Filesystems without same-directory hard links fail before mode switch.
type siBackupDestination struct {
	path, temp string
	file       *os.File
}

func prepareSIBackupDestination(path string) (*siBackupDestination, error) {
	if path == "" {
		return nil, errors.New("new private SI backup destination required")
	}

	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		return nil, errors.New("backup destination already exists or could not be checked")
	}

	f, err := os.CreateTemp(filepath.Dir(path), ".si-backup-partial-*")
	if err != nil {
		return nil, err
	}

	d := &siBackupDestination{path: path, temp: f.Name(), file: f}
	// Verify the publication primitive before changing device mode.
	check := d.temp + ".link-check"
	if err = os.Link(d.temp, check); err != nil {
		d.close()
		return nil, fmt.Errorf("backup directory must support exclusive atomic publication: %w", err)
	}

	if err = os.Remove(check); err != nil {
		d.close()
		return nil, fmt.Errorf("remove backup preflight link: %w", err)
	}

	return d, nil
}

func (d *siBackupDestination) close() {
	if d.file != nil {
		_ = d.file.Close()
	}

	_ = os.Remove(d.temp)
}
func (d *siBackupDestination) save(data []byte) error {
	if len(data) != siPhysicalFlashSize {
		return errors.New("backup must be exactly 512 KiB")
	}

	n, err := d.file.Write(data)
	if err != nil {
		return err
	}

	if n != len(data) {
		return errors.New("short backup write")
	}

	if err = d.file.Sync(); err != nil {
		return err
	}

	if err = d.file.Close(); err != nil {
		return err
	}

	d.file = nil

	back, err := os.ReadFile(d.temp)
	if err != nil || !bytes.Equal(back, data) {
		return errors.New("temporary backup readback mismatch")
	}

	if err = os.Link(d.temp, d.path); err != nil {
		return fmt.Errorf("publish private backup without overwrite: %w", err)
	}

	back, err = os.ReadFile(d.path)
	if err != nil || !bytes.Equal(back, data) {
		return errors.New("published backup readback mismatch; do not use it")
	}

	return nil
}

// Only the read-only transaction can be passed here; no programming or write
// enable callback exists in the workflow interface.
type siBackupOps struct {
	idle     func() error
	lock     func() (func(), error)
	discover func() (attachment, error)
	open     func(attachment) (*session, error)
	probe    func(context.Context, *session) (identity, error)
	enter    func(context.Context, *session, identity) error
	read     func(context.Context, string, []byte) ([]byte, error)
	save     func([]byte) error
	reset    func(context.Context, string) error
	wait     func(context.Context, attachment, identity) error
}

// Only the two proven mode-entry frames. The original flash path continues
// to use requestSIEntry (legacy frame); the current frame is backup-only.
func siBackupEntryFrame(id identity) ([]byte, error) {
	if err := validateSIBackupIdentity(attachment{kind: firmware.RF, location: "verified"}, id); err != nil {
		return nil, err
	}

	if id.main == 0x7154 {
		return siSwitchFrame(), nil
	}
	// GPA6 current frame places checksum at byte 31 of report payload.
	// Include report ID 0 on both platforms, matching configFrame and native
	// HID port.Write; verified Python Linux endpoint prefixes report ID too.
	f := configFrame(0x1f, 2)

	return f[:], nil
}

func enterSIBackupPlatform(ctx context.Context, s *session, id identity) error {
	frame, err := siBackupEntryFrame(id)
	if err != nil {
		return err
	}

	return enterSIPlatformWith(ctx, s, func(ctx context.Context, s *session) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		return write(ctx, s.config, frame)
	})
}

func readSIBackupLocked(ctx context.Context, location string, blob []byte) ([]byte, error) {
	var result []byte

	err := withSIOpenDeviceLocked(ctx, location, func(xfer siExchange, _ func(bool), check func() error) error {
		var err error
		if err = prepareSIOpenLoader(ctx, blob, xfer); err != nil {
			return err
		}

		result, err = readSIOpenPrewriteCanary(ctx, xfer, check)

		return err
	})

	return result, err
}

func runSIBackup(ctx context.Context, blob []byte, currentAllowed bool, ops siBackupOps) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// backupSI verifies the pinned blob before entering this transaction;
	// the real read callback independently verifies it again.
	if err := ops.idle(); err != nil {
		return err
	}

	release, err := ops.lock()
	if err != nil {
		return err
	}
	defer release()

	a, err := ops.discover()
	if err != nil {
		return err
	}

	s, err := ops.open(a)
	if err != nil {
		return err
	}
	defer s.close()

	id, err := ops.probe(ctx, s)
	if err != nil {
		return err
	}

	if err = validateSIBackupIdentity(a, id); err != nil {
		return err
	}

	if id.main == 0x7228 {
		if !currentAllowed {
			return errors.New("current Main 7.2.2.8 entry was validated on the custom preview only; re-run with --current-main only for that known combination")
		}

		fmt.Println("Current GPA6 backup entry: exact frame tested on custom Main 7.2.2.8 under Linux; Main active binary cannot be identified by reported version alone. Windows hardware and factory Main entry not yet validated.")
	}

	now, err := ops.discover()
	if err != nil || now != a {
		return errors.New("USB attachment changed before read-only SI entry")
	}

	if err = ctx.Err(); err != nil {
		return err
	}

	fmt.Printf("Verified original wired F5 at %s; entering BR23 for READ-ONLY backup. No flash erase or program.\n", a.location)

	if err = ops.enter(ctx, s, id); err != nil {
		return fmt.Errorf("SI entry failed; no flash erase/program attempted; inspect the original port before recovery, do not retry blindly: %w", err)
	}

	s.close()

	if err = ctx.Err(); err != nil {
		return fmt.Errorf("backup cancelled after entry; no flash write; inspect loader at original port: %w", err)
	}

	readStart := time.Now()

	before, err := ops.read(ctx, a.location, blob)
	if err != nil {
		return fmt.Errorf("SI read failed; no flash write; do not reset blindly, check exact loader at original port: %w", err)
	}

	if len(before) != siPhysicalFlashSize {
		return errors.New("SI read returned invalid size; no flash write, no backup published, no reset attempted")
	}

	if err = ctx.Err(); err != nil {
		return fmt.Errorf("backup cancelled before saving; no flash write; check loader at original port: %w", err)
	}

	if err = ops.save(before); err != nil {
		return fmt.Errorf("SI backup failed to save; no flash write or automatic reset; inspect verified loader at original port: %w", err)
	}

	fmt.Printf("Two complete SI reads matched in %s.\n", time.Since(readStart).Round(time.Millisecond))
	fmt.Printf("Private full SI backup saved and verified: %d bytes, SHA-256 %x.\n", len(before), sha256.Sum256(before))

	payload := fmt.Sprintf("%x", sha256.Sum256(before[:firmware.SIFlashSize]))
	if verifiedSISourceFlash(before, id.si) {
		fmt.Printf("Factory SI %s payload+marker verified: %s.\n", firmware.FormatVersion(id.si), payload)
	} else {
		fmt.Printf("Unknown/non-factory SI payload for reported %s: %s. Backup only; native source restrictions unchanged.\n", firmware.FormatVersion(id.si), payload)
	}

	if err = ctx.Err(); err != nil {
		return fmt.Errorf("backup saved; cancelled before reset; no flash write; inspect exact loader at original port: %w", err)
	}
	// Only after two complete reads and verified atomic saved backup. Reset
	// independently checks exact USB/loader/identity before RUN_APP. A USB
	// disconnect may interrupt the response; only the unchanged normal board
	// proves success, and no retry is attempted.
	if err = ops.reset(ctx, a.location); err != nil {
		fmt.Printf("SI backup reset response: %v; checking normal return without retry.\n", err)
	}

	if err = ops.wait(ctx, a, id); err != nil {
		return fmt.Errorf("backup saved, but normal controller return not verified; no flash write, do not retry blindly: %w", err)
	}

	return nil
}

func backupSI(ctx context.Context, loaderPath, output string, currentAllowed bool) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("native SI backup requires Linux or Windows")
	}

	if err := preflightSINormalEntry(); err != nil {
		return err
	}

	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err = verifyOpenLoader(blob); err != nil {
		return err
	}

	d, err := prepareSIBackupDestination(output)
	if err != nil {
		return err
	}
	defer d.close()

	return runSIBackup(ctx, blob, currentAllowed, siBackupOps{idle: ensureIdle, lock: usb.Lock, discover: discover, open: openDevice, probe: probe,
		enter: enterSIBackupPlatform, read: readSIBackupLocked, save: d.save, reset: resetSIOpenLoaderLocked, wait: waitSIBackupReturn})
}
