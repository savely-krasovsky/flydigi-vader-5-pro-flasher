package si

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DefaultBackupName is the file a backup goes to when none was named.
func DefaultBackupName(now time.Time) string {
	return "si-backup-" + now.Format("20060102-150405") + ".bin"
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
		return nil, errors.New("a path for the new SI backup is required")
	}

	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		return nil, errors.New("the backup file already exists or cannot be checked")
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
		return nil, fmt.Errorf("the backup directory does not support hard links: %w", err)
	}

	if err = os.Remove(link); err != nil {
		dest.close()
		return nil, fmt.Errorf("remove the hard link test file: %w", err)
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
		return errors.New("the backup must be exactly 512 KiB")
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
		return errors.New("the temporary backup file reads back differently")
	}

	if err = os.Link(d.temp, d.path); err != nil {
		return fmt.Errorf("publish the backup: %w", err)
	}

	back, err = os.ReadFile(d.path)
	if err != nil || !bytes.Equal(back, data) {
		return errors.New("the saved backup reads back differently; do not use it")
	}

	fmt.Fprintf(messages, "Backup file: %s\n", d.path)

	return nil
}

// backupName is the file a backup goes to: path, or a name with the time.
func backupName(path string) string {
	if path == "" {
		return DefaultBackupName(time.Now())
	}

	return path
}

// Backup saves the full flash of the SI chip and starts its firmware again.
// It writes nothing to the flash.
func Backup(ctx context.Context, output string) error {
	if err := supported(); err != nil {
		return err
	}

	dest, err := prepareBackupDestination(backupName(output))
	if err != nil {
		return err
	}
	defer dest.close()

	return backup(ctx, dest.save, realChip)
}

func backup(ctx context.Context, save func([]byte) error, ops chipOps) error {
	c, err := findChip(ctx, ops)
	if err != nil {
		return err
	}
	defer c.close()

	if err = c.enter(ctx); err != nil {
		return err
	}

	job := flashJob{loader: loaderBlob, running: c.running, save: save}
	err = job.run(ctx, c.location, ops.access, retryablePrewriteRead)

	si := uint16(0)
	if c.ctrl != nil {
		si = c.ctrl.id.SI
	}

	return c.finish(ctx, err, false, si)
}
