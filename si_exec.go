package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// runSIPlan is transport-independent. The caller provides checked transport
// results and a binding check. It never retries an uncertain action.
func runSIPlan(ctx context.Context, plan []siStep, check func() error, perform func(context.Context, siStep) (uint16, error)) error {
	if check == nil || perform == nil || len(plan) == 0 {
		return errors.New("missing SI plan guard or transport")
	}

	// Validate the full plan before a single operation can be issued.
	for _, step := range plan {
		n := uint32(step.length)
		if step.op == 0xfb01 {
			n = siSectorSize
		}

		if step.addr%siSectorSize != 0 || uint64(step.addr)+uint64(n) > firmware.SIFlashSize {
			return errors.New("SI plan would access a protected or unaligned range")
		}

		switch step.op {
		case 0xfb01:
			if step.length != 0 || len(step.data) != 0 {
				return errors.New("invalid SI sector erase plan")
			}
		case 0xfb04, 0xfc13:
			if n != siSectorSize && (n != 64 || step.addr != 0x1000) {
				return errors.New("invalid SI plan payload size")
			}

			if step.op == 0xfb04 && (uint32(len(step.data)) != n || firmware.UFWCRC(step.data) != step.crc) {
				return errors.New("invalid SI planned payload CRC")
			}

			if step.op == 0xfc13 && len(step.data) != 0 {
				return errors.New("unexpected SI CRC-query payload")
			}
		default:
			return errors.New("unsupported SI plan command")
		}
	}

	for i, step := range plan {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return fmt.Errorf("SI binding changed before step %d: %w", i, err)
		}

		got, err := perform(ctx, step)
		if err != nil {
			return fmt.Errorf("SI step %d failed; do not retry an uncertain update: %w", i, err)
		}

		if step.op == 0xfc13 && got != step.crc {
			return fmt.Errorf("SI CRC mismatch at %#x in step %d: got %04x, expected %04x", step.addr, i, got, step.crc)
		}

		if err := check(); err != nil {
			return fmt.Errorf("SI binding changed after step %d: %w", i, err)
		}
	}

	return nil
}
