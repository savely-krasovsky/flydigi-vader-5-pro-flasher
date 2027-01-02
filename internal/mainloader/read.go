package mainloader

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// The loader reads 60 bytes at spareBase plus a position that the host sets
// without any check. The addition wraps, so every address can be read. That
// includes the boot code below MainBase, which no update file contains.
const (
	spareBase = 0x08040000
	FlashBase = 0x08000000
	flashEnd  = 0x08100000 // the settings area ends here

	// The boot code and the two activation records.
	BootSize = firmware.MainBase - FlashBase
)

// CheckRange keeps a dump inside the flash. A read anywhere else can fault.
func CheckRange(start, size uint32) error {
	if start < FlashBase || start >= flashEnd || size == 0 || size > flashEnd-start {
		return fmt.Errorf("range must be inside %08x-%08x", uint32(FlashBase), uint32(flashEnd-1))
	}

	return nil
}

// readOnly passes on nothing but a new read position. Reports 2 to 4 write,
// activate and erase. Report 5 resets, which readMain sends itself.
type readOnly struct{ Loader }

func (r readOnly) SendFeatureReport(p []byte) error {
	if len(p) != 9 || p[0] != 1 {
		return errors.New("a dump only sets the read position")
	}

	return r.Loader.SendFeatureReport(p)
}

// seek sets the address of the next read and checks that the loader took it.
func seek(l Loader, addr uint32) error {
	p := make([]byte, 9)
	p[0] = 1
	le.PutUint32(p[1:], addr-spareBase)

	if err := l.SendFeatureReport(p); err != nil {
		return fmt.Errorf("set address %08x: %w", addr, err)
	}

	return checkPosition(l, addr)
}

func checkPosition(l Loader, addr uint32) error {
	b, err := getFeature(l, 1, 9)
	if err != nil {
		return fmt.Errorf("read position: %w", err)
	}

	if got := le.Uint32(b[1:]) + spareBase; got != addr {
		return fmt.Errorf("loader is at %08x, expected %08x", got, addr)
	}

	return nil
}

func readChunk(l Loader) ([]byte, error) {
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
func checkBase(l Loader) error {
	if err := seek(l, firmware.MainBase); err != nil {
		return err
	}

	b, err := readChunk(l)
	if err != nil {
		return fmt.Errorf("read vectors: %w", err)
	}

	stack, reset := le.Uint32(b), le.Uint32(b[4:])
	if stack>>24 != 0x20 || stack%4 != 0 || reset&1 == 0 || reset < firmware.MainBase+8 || reset >= firmware.MainBase+firmware.MainLimit {
		return fmt.Errorf("no vector table at %08x (stack %08x, reset %08x)", uint32(firmware.MainBase), stack, reset)
	}

	return nil
}

// ReadFlash copies size bytes at start without reading outside the flash.
func ReadFlash(ctx context.Context, l Loader, start, size uint32, log io.Writer) ([]byte, error) {
	if err := CheckRange(start, size); err != nil {
		return nil, err
	}

	l = readOnly{l}

	if err := checkBase(l); err != nil {
		return nil, err
	}

	if err := seek(l, start); err != nil {
		return nil, err
	}

	data := make([]byte, 0, size)
	pos := start
	progress := out.NewProgress(log, "Reading")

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
		data = append(data, b[at-from:min(loaderChunk, start+size-from)]...)

		progress.Set(len(data), int(size))
	}

	// Every read moves the loader on by one chunk. A lost or repeated reply
	// would leave it somewhere else.
	return data, checkPosition(l, pos)
}
