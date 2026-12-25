package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
)

// SwitchUsb 0x1f/02 is the legacy F5 SI command. Legacy packets place the
// checksum directly after the payload; Windows HID needs one extra zero.
func siSwitchFrame(windows bool) []byte {
	n := 32
	if windows {
		n = 33
	}

	b := make([]byte, n)
	copy(b, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

	return b
}

func validateSINormalIdentity(a attachment, id identity) error {
	if a.kind != rf || id.main != 0x7154 || id.si != 0x3518 || id.version != 0x1048 {
		return fmt.Errorf("native SI requires wired F5 with Main 7.1.5.4, SI 3.5.1.8 and RF 1.0.4.8; got %s/%s/%s", version(id.main), version(id.si), version(id.version))
	}

	return nil
}

func verifySIReturn(before, after attachment, old, id identity) error {
	if before.location != after.location || after.kind != rf || id.uid != old.uid || id.main != old.main || id.version != old.version || id.crc != old.crc || id.si != 0x3605 {
		return errors.New("returned controller port, board identity, Main/RF or SI version did not match update plan")
	}

	return nil
}

func waitSINormal(ctx context.Context, before attachment, old identity) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var last error

	for {
		a, err := discover()
		if err == nil && a.location == before.location && a.kind == rf {
			s, err := openDevice(a)
			if err == nil {
				id, err := probe(ctx, s)
				s.close()

				if err == nil {
					if id.uid != old.uid {
						return errors.New("different board returned; stop")
					}

					if err = verifySIReturn(before, a, old, id); err == nil {
						fmt.Printf("Controller returned at same port, same board, Main %s, SI %s, RF %s.\n", version(id.main), version(id.si), version(id.version))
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
			return fmt.Errorf("could not verify SI after restart: %w (last check: %v)", ctx.Err(), last)
		case <-time.After(time.Second):
		}
	}
}

// Full native workflow holds one exclusive lock across normal identification,
// mode switch, guarded flash, reset and post-restart identity verification.
func updateSIOpen(ctx context.Context, loaderPath, sourcePath, targetPath, backupPath string) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("native SI updates currently require Linux or experimental Windows")
	}

	if loaderPath == "" || sourcePath == "" || targetPath == "" || backupPath == "" {
		return errors.New("SI requires --loader, --source and --backup")
	}

	b, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(b); err != nil {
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
		return errors.New("only verified stock SI 3518 -> 3605 supported")
	}

	if _, err := siFactoryPayload(source); err != nil {
		return err
	}

	if _, err := siFactoryPayload(target); err != nil {
		return err
	}

	if _, err := os.Lstat(backupPath); !os.IsNotExist(err) {
		return errors.New("backup destination already exists or could not be checked")
	}

	if err := ensureIdle(); err != nil {
		return err
	}

	release, err := lockDevice()
	if err != nil {
		return err
	}
	defer release()

	a, err := discover()
	if err != nil {
		return err
	}

	s, err := openDevice(a)
	if err != nil {
		return err
	}
	defer s.close()

	id, err := probe(ctx, s)
	if err != nil {
		return err
	}

	if err := validateSINormalIdentity(a, id); err != nil {
		return err
	}

	now, err := discover()
	if err != nil || now != a {
		return errors.New("USB attachment changed before mode switch")
	}

	fmt.Println("Verified original wired F5 and source versions. Switching to BR23 for backup and review; no flash write yet.")

	if err := enterSIPlatform(ctx, s); err != nil {
		return err
	}

	s.close()

	if err := flashSIOpenWith(ctx, a.location, loaderPath, sourcePath, targetPath, backupPath, withSIOpenDeviceLocked); err != nil {
		return err
	}
	// RUN_APP may disconnect USB before acknowledgement. Do not retry:
	// only the same board with the verified target SI version proves success.
	if err := resetSIOpenLoaderLocked(ctx, a.location); err != nil {
		fmt.Printf("SI reset response: %v\n", err)
	}

	return waitSINormal(ctx, a, id)
}
