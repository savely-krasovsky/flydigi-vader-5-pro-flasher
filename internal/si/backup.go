package si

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

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// validateBackupIdentity accepts the version combinations a backup was tested
// with: Main 7.1.5.4 with any known SI, or Main 7.2.2.8 with SI 3.6.0.5.
func validateBackupIdentity(at device.Attachment, id device.Identity) error {
	_, known := findVariant(id.SI)
	legacy := id.Main == mainLegacy && known

	current := id.Main == mainCurrent && id.SI == firmware.SI3605
	if at.Location == "" || at.Kind != firmware.RF || id.Version != rfVersion || (!legacy && !current) {
		return fmt.Errorf("SI backup requires wired F5 with RF 1.0.4.8, Main 7.1.5.4 with SI 3.5.1.7/3.5.1.8/3.6.0.5, or Main 7.2.2.8 with SI 3.6.0.5; got %s/%s/%s", firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(id.Version))
	}

	return nil
}

// verifyBackupReturn checks that the controller came back on the same port
// with the identity it had: a backup changes nothing.
func verifyBackupReturn(before, after device.Attachment, old, id device.Identity) error {
	if before.Location != after.Location || before.Kind != firmware.RF || after.Kind != firmware.RF || old != id {
		return errors.New("returned port, board identity, firmware version or RF CRC changed after SI backup")
	}

	return nil
}

// waitBackupReturn waits up to a minute for the unchanged controller.
func waitBackupReturn(ctx context.Context, before device.Attachment, old device.Identity) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var last error

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("normal return verification cancelled: %w", err)
		}

		at, err := device.Discover()
		if err == nil && at.Location == before.Location && at.Kind == firmware.RF {
			session, err := device.Open(at)
			if err == nil {
				id, err := device.Probe(ctx, session)
				session.Close()

				if err == nil {
					if id.UID != old.UID {
						return errors.New("different board returned; stop")
					}

					if err = verifyBackupReturn(before, at, old, id); err == nil {
						fmt.Fprintf(messages, "Original controller returned at %s: Main %s, SI %s, RF %s, CRC %08x unchanged.\n", at.Location, firmware.FormatVersion(id.Main), firmware.FormatVersion(id.SI), firmware.FormatVersion(id.Version), id.CRC)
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

// backupDestination is a backup file reserved before the chip leaves its
// normal mode. The data goes to a temporary file in the same directory and is
// then hard-linked to the final name, so the backup appears complete or not
// at all, and never replaces an existing file.
type backupDestination struct {
	path, temp string
	file       *os.File
}

// prepareBackupDestination reserves path. It fails if the file exists or the
// directory does not support hard links.
func prepareBackupDestination(path string) (*backupDestination, error) {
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

	temp, err := os.CreateTemp(filepath.Dir(path), ".si-backup-partial-*")
	if err != nil {
		return nil, err
	}

	dest := &backupDestination{path: path, temp: temp.Name(), file: temp}
	// Try a hard link now: later the chip is already in BR23 mode.
	link := dest.temp + ".link-check"
	if err = os.Link(dest.temp, link); err != nil {
		dest.close()
		return nil, fmt.Errorf("backup directory must support exclusive atomic publication: %w", err)
	}

	if err = os.Remove(link); err != nil {
		dest.close()
		return nil, fmt.Errorf("remove backup preflight link: %w", err)
	}

	return dest, nil
}

// close removes the temporary file.
func (d *backupDestination) close() {
	if d.file != nil {
		_ = d.file.Close()
	}

	_ = os.Remove(d.temp)
}

// save writes the backup, reads it back and publishes it under its final name.
func (d *backupDestination) save(data []byte) error {
	if len(data) != physicalFlashSize {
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

// backupOps are the steps of a backup. None of them can write to flash.
type backupOps struct {
	idle     func() error
	lock     func() (func(), error)
	discover func() (device.Attachment, error)
	open     func(device.Attachment) (*device.Session, error)
	probe    func(context.Context, *device.Session) (device.Identity, error)
	enter    func(context.Context, *device.Session, device.Identity) error
	read     func(context.Context, string, []byte) ([]byte, error)
	save     func([]byte) error
	reset    func(context.Context, string) error
	wait     func(context.Context, device.Attachment, device.Identity) error
}

// backupEntryFrame is the report that switches the SI chip to BR23 mode. Main
// 7.1.5.4 takes the legacy frame, Main 7.2.2.8 the current one.
func backupEntryFrame(id device.Identity) ([]byte, error) {
	if err := validateBackupIdentity(device.Attachment{Kind: firmware.RF, Location: "verified"}, id); err != nil {
		return nil, err
	}

	if id.Main == mainLegacy {
		return switchFrame(), nil
	}
	// The current frame has its checksum in byte 31 and report ID 0 in front.
	frame := device.ConfigFrame(0x1f, 2)

	return frame[:], nil
}

// enterBR23ForBackup switches the SI chip to BR23 mode.
func enterBR23ForBackup(ctx context.Context, session *device.Session, id device.Identity) error {
	frame, err := backupEntryFrame(id)
	if err != nil {
		return err
	}

	return enterBR23With(ctx, session, func(ctx context.Context, session *device.Session) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		return device.Write(ctx, session.Config, frame)
	})
}

// readBackupLocked starts the loader and reads the whole flash.
func readBackupLocked(ctx context.Context, location string, blob []byte) ([]byte, error) {
	var result []byte

	err := withDeviceLocked(ctx, location, func(xfer exchange, _ func(bool), check func() error) error {
		var err error
		if err = prepareLoader(ctx, blob, xfer); err != nil {
			return err
		}

		result, err = readPrewriteCanary(ctx, xfer, check)

		return err
	})

	return result, err
}

// runBackup identifies the controller, switches the SI chip to BR23 mode,
// saves its flash and restarts it.
func runBackup(ctx context.Context, blob []byte, currentAllowed bool, ops backupOps) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	ctrl, err := identifyController(ctx, controllerOps{
		idle:     ops.idle,
		lock:     ops.lock,
		discover: ops.discover,
		open:     ops.open,
		probe:    ops.probe,
	})
	if err != nil {
		return err
	}
	defer ctrl.close()

	at, session, id := ctrl.at, ctrl.session, ctrl.id

	if err = validateBackupIdentity(at, id); err != nil {
		return err
	}

	if id.Main == mainCurrent {
		if !currentAllowed {
			return errors.New("current Main 7.2.2.8 entry was validated on the custom preview only; re-run with --current-main only for that known combination")
		}

		fmt.Fprintln(messages, "Current GPA6 backup entry: exact frame tested on custom Main 7.2.2.8 under Linux; Main active binary cannot be identified by reported version alone. Windows hardware and factory Main entry not yet validated.")
	}

	if !ctrl.stillAttached() {
		return errors.New("USB attachment changed before read-only SI entry")
	}

	if err = ctx.Err(); err != nil {
		return err
	}

	fmt.Fprintf(messages, "Verified original wired F5 at %s; entering BR23 for READ-ONLY backup. No flash erase or program.\n", at.Location)

	if err = ops.enter(ctx, session, id); err != nil {
		return fmt.Errorf("SI entry failed; no flash erase/program attempted; inspect the original port before recovery, do not retry blindly: %w", err)
	}

	session.Close()

	if err = ctx.Err(); err != nil {
		return fmt.Errorf("backup cancelled after entry; no flash write; inspect loader at original port: %w", err)
	}

	readStart := time.Now()

	before, err := ops.read(ctx, at.Location, blob)
	if err != nil {
		return fmt.Errorf("SI read failed; no flash write; do not reset blindly, check exact loader at original port: %w", err)
	}

	if len(before) != physicalFlashSize {
		return errors.New("SI read returned invalid size; no flash write, no backup published, no reset attempted")
	}

	if err = ctx.Err(); err != nil {
		return fmt.Errorf("backup cancelled before saving; no flash write; check loader at original port: %w", err)
	}

	if err = ops.save(before); err != nil {
		return fmt.Errorf("SI backup failed to save; no flash write or automatic reset; inspect verified loader at original port: %w", err)
	}

	fmt.Fprintf(messages, "Two complete SI reads matched in %s.\n", time.Since(readStart).Round(time.Millisecond))
	fmt.Fprintf(messages, "Private full SI backup saved and verified: %d bytes, SHA-256 %x.\n", len(before), sha256.Sum256(before))

	payload := fmt.Sprintf("%x", sha256.Sum256(before[:firmware.SIFlashSize]))
	if verifiedSourceFlash(before, id.SI) {
		fmt.Fprintf(messages, "Factory SI %s payload+marker verified: %s.\n", firmware.FormatVersion(id.SI), payload)
	} else {
		fmt.Fprintf(messages, "Unknown/non-factory SI payload for reported %s: %s. Backup only; native source restrictions unchanged.\n", firmware.FormatVersion(id.SI), payload)
	}

	if err = ctx.Err(); err != nil {
		return fmt.Errorf("backup saved; cancelled before reset; no flash write; inspect exact loader at original port: %w", err)
	}
	// The chip may drop off USB before it answers the reset, so an error is
	// only reported. What counts is the controller that comes back.
	if err = ops.reset(ctx, at.Location); err != nil {
		fmt.Fprintf(messages, "SI backup reset response: %v; checking normal return without retry.\n", err)
	}

	if err = ops.wait(ctx, at, id); err != nil {
		return fmt.Errorf("backup saved, but normal controller return not verified; no flash write, do not retry blindly: %w", err)
	}

	return nil
}

// Backup saves the full flash and restarts the controller.
func Backup(ctx context.Context, loaderPath, output string, currentAllowed bool) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("native SI backup requires Linux or Windows")
	}

	if err := preflightEntry(); err != nil {
		return err
	}

	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err = verifyOpenLoader(blob); err != nil {
		return err
	}

	d, err := prepareBackupDestination(output)
	if err != nil {
		return err
	}
	defer d.close()

	return runBackup(ctx, blob, currentAllowed, backupOps{
		idle:     realController.idle,
		lock:     realController.lock,
		discover: realController.discover,
		open:     realController.open,
		probe:    realController.probe,
		enter:    enterBR23ForBackup,
		read:     readBackupLocked,
		save:     d.save,
		reset:    resetLoaderLocked,
		wait:     waitBackupReturn,
	})
}
