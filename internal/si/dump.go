package si

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// The mask ROM of the BR23, as the chip maps it.
const (
	romAddress uint32 = 0x110000
	romSize    uint32 = 0x4000
)

// romRead tells whether the command reads one block of the mask ROM.
func romRead(out bool, cdb [16]byte, data []byte) bool {
	addr := binary.BigEndian.Uint32(cdb[2:6])

	return !out && len(data) == 512 && addr%512 == 0 && addr >= romAddress && addr+512 <= romAddress+romSize &&
		cdb == loaderCDB(opRAMRead, addr, 512, nil)
}

// DumpROM saves the mask ROM of a chip that is in BR23 mode, before a loader
// is started: the ROM itself answers the memory read. What was read is saved
// even if a later block fails.
func DumpROM(ctx context.Context, location, output string) error {
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("the output file already exists or cannot be checked")
	}

	return withDevice(ctx, location, func(xfer exchange, _ func(bool), _ func() error) error {
		data := make([]byte, 0, romSize)

		var failed error

		for off := uint32(0); off < romSize; off += 512 {
			block := make([]byte, 512)
			if err := xfer(ctx, false, loaderCDB(opRAMRead, romAddress+off, 512, nil), block); err != nil {
				failed = fmt.Errorf("ROM read at %#x: %w", romAddress+off, err)
				break
			}

			data = append(data, block...)
		}

		if len(data) != 0 {
			if err := saveFlash(output, data); err != nil {
				return err
			}

			fmt.Fprintf(messages, "Saved %d bytes of the mask ROM from %#x.\n", len(data), romAddress)
		}

		return failed
	})
}

// Dump saves the full flash of a chip that is already in BR23 mode.
func Dump(ctx context.Context, location, loaderPath, output string) error {
	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(blob); err != nil {
		return err
	}

	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("the output file already exists or cannot be checked")
	}

	return withDevice(ctx, location, func(xfer exchange, enable func(bool), check func() error) error {
		data, err := readPhysicalFlash(ctx, blob, xfer)
		if err != nil {
			return err
		}

		return saveFlash(output, data)
	})
}
