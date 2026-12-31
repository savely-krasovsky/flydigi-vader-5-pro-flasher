package si

import (
	"context"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// runPlan checks the whole plan and then performs it step by step. check runs
// before and after every step. A failed step is never repeated.
func runPlan(
	ctx context.Context,
	plan []planStep,
	check func() error,
	perform func(context.Context, planStep) (uint16, error),
) error {
	if check == nil || perform == nil || len(plan) == 0 {
		return errors.New("missing SI plan guard or transport")
	}

	// Nothing is sent until every step has passed.
	for _, step := range plan {
		size := uint32(step.length)
		if step.op == opErase {
			size = sectorSize
		}

		if step.addr%sectorSize != 0 || uint64(step.addr)+uint64(size) > firmware.SIFlashSize {
			return errors.New("SI plan would access a protected or unaligned range")
		}

		switch step.op {
		case opErase:
			if step.length != 0 || len(step.data) != 0 {
				return errors.New("invalid SI sector erase plan")
			}
		case opProgram, opCheckCRC:
			if size != sectorSize && (size != 64 || step.addr != 0x1000) {
				return errors.New("invalid SI plan payload size")
			}

			if step.op == opProgram && (uint32(len(step.data)) != size || firmware.UFWCRC(step.data) != step.crc) {
				return errors.New("invalid SI planned payload CRC")
			}

			if step.op == opCheckCRC && len(step.data) != 0 {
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
			return fmt.Errorf("the SI chip was reconnected before step %d: %w", i, err)
		}

		got, err := perform(ctx, step)
		if err != nil {
			return fmt.Errorf("SI step %d failed; the flash may be partly written, do not retry: %w", i, err)
		}

		if step.op == opCheckCRC && got != step.crc {
			return fmt.Errorf("SI CRC mismatch at %#x in step %d: got %04x, expected %04x", step.addr, i, got, step.crc)
		}

		if err := check(); err != nil {
			return fmt.Errorf("the SI chip was reconnected after step %d: %w", i, err)
		}
	}

	return nil
}
