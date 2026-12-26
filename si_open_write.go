package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func validateSIOpenCommand(out bool, c [16]byte, data []byte, writeEnabled bool) error {
	op := binary.BigEndian.Uint16(c[:2])
	addr := binary.BigEndian.Uint32(c[2:6])

	length := uint16(len(data))
	if len(data) > 512 || len(data) == 0 {
		return errors.New("invalid SI transfer length")
	}

	switch op {
	case 0xfb06, 0xfd07:
		if out != (op == 0xfb06) || length != 512 || addr < siROMAddress || uint64(addr)+512 > uint64(siROMAddress)+siOpenLoaderSize ||
			addr%512 != 0 || c != siOpenCDB(op, addr, 512, data) {
			return errors.New("invalid SI RAM transfer")
		}
	case 0xfb08:
		if out || length != 16 || c != siOpenCDB(op, siROMAddress, 1, nil) {
			return errors.New("invalid SI RAM jump")
		}
	case 0xfc0a, 0xfc14:
		if out || length != 16 || c != siOpenCDB(op, 0, 0, nil) {
			return errors.New("invalid SI loader query")
		}
	case 0xfd05:
		if out || length != 256 || addr%256 != 0 || uint64(addr)+256 > siPhysicalFlashSize || c != siOpenCDB(op, addr, 256, nil) {
			return errors.New("invalid SI flash read")
		}
	case 0xfb01:
		if !writeEnabled || out || length != 16 || addr%siSectorSize != 0 || uint64(addr)+siSectorSize > firmware.SIFlashSize ||
			c != siOpenCDB(op, addr, 0, nil) {
			return errors.New("SI erase guard refused command")
		}
	case 0xfb04:
		if !writeEnabled || !out || (length != 256 && (length != 64 || addr != 0x1000)) ||
			addr%256 != 0 || uint64(addr)+uint64(length) > firmware.SIFlashSize || c != siOpenCDB(op, addr, length, data) {
			return errors.New("SI program guard refused command")
		}
	default:
		return errors.New("unsupported SI command")
	}

	return nil
}

func readSIOpenRange(ctx context.Context, xfer siExchange, addr uint32, size int) ([]byte, error) {
	// Loader buffer is 256. For the temporary 64-byte header read, use the
	// same 256-byte transfer but only compare the requested leading bytes.
	if size <= 0 || size > siSectorSize || addr%256 != 0 || uint64(addr)+uint64(size) > siPhysicalFlashSize {
		return nil, errors.New("invalid SI readback range")
	}

	n := (size + 255) &^ 255

	buf := make([]byte, n)
	for off := 0; off < n; off += 256 {
		if err := xfer(ctx, false, siOpenCDB(0xfd05, addr+uint32(off), 256, nil), buf[off:off+256]); err != nil {
			return nil, err
		}
	}

	return buf[:size], nil
}

// Execute exactly the independently matched factory sector plan using the
// public loader's raw 256-byte write commands, not the encrypted DLL session.
// Every erase must read back all FF and every page write must match exactly.
// No retry, even after an uncertain ACK. The original, verified physical
// dump and full postflight read preserve all bytes outside the stock range.
func executeSIOpenPlan(ctx context.Context, xfer siExchange, original, target []byte) error {
	if len(original) != siPhysicalFlashSize || len(target) != firmware.SIFlashSize {
		return errors.New("invalid SI physical or target image size")
	}

	plan, err := buildSIPlanBytes(target)
	if err != nil {
		return err
	}
	// The first erase is sector 1. Verify both neighboring sectors after it
	// before allowing further commands; this catches an unexpected geometry.
	firstErase := true
	perform := func(ctx context.Context, step siStep) (uint16, error) {
		switch step.op {
		case 0xfb01:
			reply := make([]byte, 16)
			if err := xfer(ctx, false, siOpenCDB(0xfb01, step.addr, 0, nil), reply); err != nil {
				return 0, err
			}

			if !bytes.Equal(reply[:2], []byte{0xfb, 0x01}) {
				return 0, errors.New("unexpected sector erase response")
			}

			after, err := readSIOpenRange(ctx, xfer, step.addr, siSectorSize)
			if err != nil {
				return 0, err
			}

			if !bytes.Equal(after, bytes.Repeat([]byte{0xff}, siSectorSize)) {
				return 0, errors.New("sector did not erase exactly")
			}

			if firstErase {
				for _, neighbor := range []uint32{0, 2 * siSectorSize} {
					b, err := readSIOpenRange(ctx, xfer, neighbor, siSectorSize)
					if err != nil {
						return 0, err
					}

					if !bytes.Equal(b, original[neighbor:neighbor+siSectorSize]) {
						return 0, errors.New("neighboring sector changed unexpectedly")
					}
				}

				firstErase = false
			}

			return 0, nil
		case 0xfb04:
			for off := 0; off < len(step.data); off += 256 {
				end := min(off+256, len(step.data))
				p := step.data[off:end]

				a := step.addr + uint32(off)
				if err := xfer(ctx, true, siOpenCDB(0xfb04, a, uint16(len(p)), p), p); err != nil {
					return 0, err
				}

				b, err := readSIOpenRange(ctx, xfer, a, len(p))
				if err != nil {
					return 0, err
				}

				if !bytes.Equal(b, p) {
					return 0, fmt.Errorf("page readback mismatch at %#x", a)
				}
			}

			return 0, nil
		case 0xfc13:
			b, err := readSIOpenRange(ctx, xfer, step.addr, int(step.length))
			if err != nil {
				return 0, err
			}

			return firmware.UFWCRC(b), nil
		default:
			return 0, errors.New("unapproved SI plan operation")
		}
	}

	return runSIPlan(ctx, plan, func() error { return ctx.Err() }, perform)
}
