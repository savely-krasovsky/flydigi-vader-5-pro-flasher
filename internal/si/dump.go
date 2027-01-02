package si

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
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
func DumpROM(ctx context.Context, output string) error {
	location, err := LoaderPort()
	if err != nil {
		return err
	}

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

			out.Done(messages, "saved %d bytes of the mask ROM from %#x to %s.", len(data), romAddress, output)
		}

		return failed
	})
}
