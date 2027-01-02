package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// validateCommand is the last check before a command reaches the chip. It
// accepts only the commands the update uses, with their exact sizes, address
// ranges and command blocks. Erase and program also need writeEnabled.
func validateCommand(out bool, cdb [16]byte, data []byte, writeEnabled bool) error {
	op := binary.BigEndian.Uint16(cdb[:2])
	addr := binary.BigEndian.Uint32(cdb[2:6])

	length := uint16(len(data))
	if len(data) > 512 || len(data) == 0 {
		return errors.New("invalid SI transfer length")
	}

	switch op {
	case opRAMRead:
		if romRead(out, cdb, data) {
			break
		}

		fallthrough
	case opRAMWrite:
		if out != (op == opRAMWrite) || length != 512 || addr < loaderAddress || uint64(addr)+512 > uint64(loaderAddress)+loaderSize ||
			addr%512 != 0 || cdb != loaderCDB(op, addr, 512, data) {
			return errors.New("invalid SI RAM transfer")
		}
	case opJump:
		if out || length != 16 || cdb != loaderCDB(op, loaderAddress, 1, nil) {
			return errors.New("invalid SI RAM jump")
		}
	case opNORIdentity, opBufferSize:
		if out || length != 16 || cdb != loaderCDB(op, 0, 0, nil) {
			return errors.New("invalid SI loader query")
		}
	case opFlashRead:
		if out || length != 256 || addr%256 != 0 || uint64(addr)+256 > physicalFlashSize || cdb != loaderCDB(op, addr, 256, nil) {
			return errors.New("invalid SI flash read")
		}
	case opErase:
		if !writeEnabled || out || length != 16 || addr%sectorSize != 0 || uint64(addr)+sectorSize > firmware.SIFlashSize ||
			cdb != loaderCDB(op, addr, 0, nil) {
			return errors.New("SI erase guard refused command")
		}
	case opProgram:
		if !writeEnabled || !out || (length != 256 && (length != 64 || addr != 0x1000)) ||
			addr%256 != 0 || uint64(addr)+uint64(length) > firmware.SIFlashSize || cdb != loaderCDB(op, addr, length, data) {
			return errors.New("SI program guard refused command")
		}
	default:
		return errors.New("unsupported SI command")
	}

	return nil
}

// readRange reads size bytes of flash at addr.
func readRange(ctx context.Context, xfer exchange, addr uint32, size int) ([]byte, error) {
	// The loader moves 256 bytes at a time. A shorter range, such as the
	// 64-byte temporary header, is read as one transfer and then cut.
	if size <= 0 || size > sectorSize || addr%256 != 0 || uint64(addr)+uint64(size) > physicalFlashSize {
		return nil, errors.New("invalid SI readback range")
	}

	padded := (size + 255) &^ 255

	data := make([]byte, padded)
	for off := 0; off < padded; off += 256 {
		if err := xfer(ctx, false, loaderCDB(opFlashRead, addr+uint32(off), 256, nil), data[off:off+256]); err != nil {
			return nil, err
		}
	}

	return data[:size], nil
}

// executePlan writes target over the first firmware.SIFlashSize bytes of
// flash. Every erased sector must read back blank and every programmed page
// as written. A failed step is final; on Windows the transport repeats a
// single command after a transient error. original is the flash as read before.
func executePlan(ctx context.Context, xfer exchange, original, target []byte) error {
	if len(original) != physicalFlashSize || len(target) != firmware.SIFlashSize {
		return errors.New("invalid SI physical or target image size")
	}

	plan, err := buildPlanBytes(target)
	if err != nil {
		return err
	}
	// The first erase is sector 1. Both neighbors are read after it, which
	// catches a chip with another sector size.
	firstErase := true
	perform := func(ctx context.Context, step planStep) (uint16, error) {
		switch step.op {
		case opErase:
			reply := make([]byte, 16)
			if err := xfer(ctx, false, loaderCDB(opErase, step.addr, 0, nil), reply); err != nil {
				return 0, err
			}

			if !bytes.Equal(reply[:2], []byte{0xfb, 0x01}) {
				return 0, errors.New("unexpected sector erase response")
			}

			after, err := readRange(ctx, xfer, step.addr, sectorSize)
			if err != nil {
				return 0, err
			}

			if !bytes.Equal(after, bytes.Repeat([]byte{0xff}, sectorSize)) {
				return 0, errors.New("the erased sector is not blank")
			}

			if firstErase {
				for _, neighbor := range []uint32{0, 2 * sectorSize} {
					got, err := readRange(ctx, xfer, neighbor, sectorSize)
					if err != nil {
						return 0, err
					}

					if !bytes.Equal(got, original[neighbor:neighbor+sectorSize]) {
						return 0, errors.New("a neighboring sector changed")
					}
				}

				firstErase = false
			}

			return 0, nil
		case opProgram:
			for off := 0; off < len(step.data); off += 256 {
				end := min(off+256, len(step.data))
				page := step.data[off:end]

				addr := step.addr + uint32(off)
				if err := xfer(ctx, true, loaderCDB(opProgram, addr, uint16(len(page)), page), page); err != nil {
					return 0, err
				}

				got, err := readRange(ctx, xfer, addr, len(page))
				if err != nil {
					return 0, err
				}

				if !bytes.Equal(got, page) {
					return 0, fmt.Errorf("the page at %#x reads back differently", addr)
				}
			}

			return 0, nil
		case opCheckCRC:
			got, err := readRange(ctx, xfer, step.addr, int(step.length))
			if err != nil {
				return 0, err
			}

			return firmware.UFWCRC(got), nil
		default:
			return 0, errors.New("unapproved SI plan operation")
		}
	}

	progress, done := out.NewProgress(messages, "Writing"), 0

	return runPlan(ctx, plan, func() error { return ctx.Err() }, func(ctx context.Context, step planStep) (uint16, error) {
		crc, err := perform(ctx, step)
		if err == nil {
			done++
			progress.Set(done, len(plan))
		}

		return crc, err
	})
}
