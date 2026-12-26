package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// dumpOptions names the output file and the flash range of a dump.
type dumpOptions struct {
	path        string
	start, size uint32
}

// dump saves a part of the Main flash. It requests update mode but sends the
// loader no report that writes or erases.
func (u *updater) dump(ctx context.Context, o dumpOptions) error {
	a, err := u.discover()
	if err != nil {
		return err
	}

	if a.kind != firmware.Main.Connection() {
		return fmt.Errorf("connected %s, a dump needs the controller on a cable", a.kind)
	}

	s, err := u.open(a)
	if err != nil {
		return err
	}
	defer s.close()

	id, err := u.identify(ctx, s)
	if err != nil {
		return err
	}

	fmt.Fprintf(u.out, "Vader 5 Pro F5 at %s\nMain %s\n", a.location, firmware.FormatVersion(id.main))

	w, err := u.prepareLoader(a)
	if err != nil {
		return fmt.Errorf("prepare Main loader: %w", err)
	}
	defer w.Close()

	if err := u.ensureIdle(); err != nil {
		return err
	}

	// Fail on an existing file before the controller leaves normal mode.
	f, err := os.OpenFile(o.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	data, err := u.readMain(ctx, s, w, o, legacyMain(id.main))
	if err == nil {
		_, err = f.Write(data)
	}

	if cerr := f.Close(); err == nil {
		err = cerr
	}

	fmt.Fprintln(u.out, "Nothing was written to the controller.")

	if err != nil {
		os.Remove(o.path)
		return err
	}

	fmt.Fprintf(u.out, "Saved %08x-%08x to %s, %d bytes\nSHA-256: %x\n", o.start, o.start+o.size-1, o.path, len(data), sha256.Sum256(data))

	return nil
}

func (u *updater) readMain(ctx context.Context, s *session, w loaderWaiter, o dumpOptions, legacy bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, loaderTimeout)
	defer cancel()

	acked, err := requestModeWith(ctx, s.config, 0, legacy, legacy)
	if err != nil {
		return nil, fmt.Errorf("switch to Main mode: %w", err)
	}

	if !acked {
		fmt.Fprintln(u.out, "Main did not acknowledge the mode switch; waiting for the loader on the same USB port.")
	}

	// The normal USB device is about to disappear.
	s.close()

	l, err := w.Wait(ctx)
	if err != nil {
		return nil, fmt.Errorf("wait for Main loader: %w", err)
	}
	defer l.Close()

	fmt.Fprintln(u.out, "Main loader found. Reading.")

	data, err := readFlash(ctx, l, o.start, o.size, u.out)

	// Without a reset the controller stays in update mode for two minutes.
	if rerr := restart(l); rerr != nil {
		fmt.Fprintf(u.out, "The controller did not take the reset (%v). It restarts by itself within two minutes.\n", rerr)
	}

	return data, err
}
