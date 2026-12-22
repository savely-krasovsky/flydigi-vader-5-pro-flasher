package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
)

// The loader reads 60 bytes at spareBase plus a position that the host sets
// without any check. The addition wraps, so every address can be read. That
// includes the boot code below mainBase, which no update file contains.
const (
	spareBase = 0x08040000
	flashBase = 0x08000000
	flashEnd  = 0x08100000 // the settings area ends here

	// The boot code and the two activation records.
	bootSize = mainBase - flashBase
)

// checkRange keeps a dump inside the flash. A read anywhere else can fault.
func checkRange(start, size uint32) error {
	if start < flashBase || start >= flashEnd || size == 0 || size > flashEnd-start {
		return fmt.Errorf("range must be inside %08x-%08x", uint32(flashBase), uint32(flashEnd-1))
	}

	return nil
}

// readOnly passes on nothing but a new read position. Reports 2 to 4 write,
// activate and erase. Report 5 resets, which readMain sends itself.
type readOnly struct{ loader }

func (r readOnly) SendFeatureReport(p []byte) error {
	if len(p) != 9 || p[0] != 1 {
		return errors.New("a dump only sets the read position")
	}

	return r.loader.SendFeatureReport(p)
}

// seek sets the address of the next read and checks that the loader took it.
func seek(l loader, addr uint32) error {
	p := make([]byte, 9)
	p[0] = 1
	le.PutUint32(p[1:], addr-spareBase)

	if err := l.SendFeatureReport(p); err != nil {
		return fmt.Errorf("set address %08x: %w", addr, err)
	}

	return checkPosition(l, addr)
}

func checkPosition(l loader, addr uint32) error {
	b, err := getFeature(l, 1, 9)
	if err != nil {
		return fmt.Errorf("read position: %w", err)
	}

	if got := le.Uint32(b[1:]) + spareBase; got != addr {
		return fmt.Errorf("loader is at %08x, expected %08x", got, addr)
	}

	return nil
}

func readChunk(l loader) ([]byte, error) {
	b, err := getFeature(l, 2, loaderReportSize)
	if err != nil {
		return nil, err
	}

	if le.Uint16(b[1:]) != loaderChunk {
		return nil, fmt.Errorf("unexpected chunk length %d", le.Uint16(b[1:]))
	}

	return b[3:], nil
}

// checkBase reads the vector table of the running image. Its shape shows that
// positions map to addresses as expected before anything else is read.
func checkBase(l loader) error {
	if err := seek(l, mainBase); err != nil {
		return err
	}

	b, err := readChunk(l)
	if err != nil {
		return fmt.Errorf("read vectors: %w", err)
	}

	stack, reset := le.Uint32(b), le.Uint32(b[4:])
	if stack>>24 != 0x20 || stack%4 != 0 || reset&1 == 0 || reset < mainBase+8 || reset >= mainBase+mainLimit {
		return fmt.Errorf("no vector table at %08x (stack %08x, reset %08x)", uint32(mainBase), stack, reset)
	}

	return nil
}

// readFlash copies size bytes at start without reading outside the flash.
func readFlash(ctx context.Context, l loader, start, size uint32, log io.Writer) ([]byte, error) {
	if err := checkRange(start, size); err != nil {
		return nil, err
	}

	l = readOnly{l}

	if err := checkBase(l); err != nil {
		return nil, err
	}

	if err := seek(l, start); err != nil {
		return nil, err
	}

	out := make([]byte, 0, size)
	next, pos := uint32(10), start

	for at := start; at < start+size; at += loaderChunk {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("read at %08x: %w", at, err)
		}

		// A reply always holds 60 bytes. Step back for the last bytes of the flash.
		from := min(at, flashEnd-loaderChunk)
		if from != at {
			if err := seek(l, from); err != nil {
				return nil, err
			}
		}

		b, err := readChunk(l)
		if err != nil {
			return nil, fmt.Errorf("read at %08x: %w", at, err)
		}

		pos = from + loaderChunk
		out = append(out, b[at-from:min(loaderChunk, start+size-from)]...)

		for ; next <= 100 && uint64(len(out))*100/uint64(size) >= uint64(next); next += 10 {
			fmt.Fprintf(log, "Main read: %d%%\n", next)
		}
	}

	// Every read moves the loader on by one chunk. A lost or repeated reply
	// would leave it somewhere else.
	return out, checkPosition(l, pos)
}

// dump saves a part of the Main flash. It requests update mode but sends the
// loader no report that writes or erases.
func (u *updater) dump(ctx context.Context, o options) error {
	a, err := u.discover()
	if err != nil {
		return err
	}

	if a.kind != mainChip.connection() {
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

	fmt.Fprintf(u.out, "Vader 5 Pro F5 at %s\nMain %s\n", a.location, version(id.main))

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

	data, err := u.readMain(ctx, s, w, o, id.main < 0x7200)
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

func (u *updater) readMain(ctx context.Context, s *session, w loaderWaiter, o options, legacy bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, loaderTimeout)
	defer cancel()

	acked, err := requestModeWith(ctx, s.config, 0, legacy, legacy)
	if err != nil {
		return nil, fmt.Errorf("switch to Main mode: %w", err)
	}

	if !acked {
		fmt.Fprintln(u.out, "Main 7.1.5.4 did not acknowledge the mode switch; waiting for the loader on the same USB port.")
	}

	// The normal USB device is about to disappear.
	s.close()

	l, err := w.wait(ctx)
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
