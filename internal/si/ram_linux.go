package si

import (
	"context"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

func checkRAMResult(h sgIOHeader) error {
	if h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 || h.info&1 != 0 {
		return fmt.Errorf(
			"SI RAM transport failure (status=%d host=%d driver=%d)",
			h.status,
			h.hostStatus,
			h.driverStatus,
		)
	}
	// The BR23 ROM reports the full length as residual for some commands
	// even when all data arrived. The readback is compared separately.
	if h.residual != 0 && h.residual != ramProbeSize {
		return errors.New("unexpected SI RAM transfer residual")
	}

	return nil
}

// ProbeRAM writes, reads and restores one block of RAM.
func ProbeRAM(ctx context.Context, location string) error {
	return withLoader(ctx, location, true, func(fd int, check func() error) error {
		err := verifyRAM(ctx, func(ctx context.Context, out bool, cdb [16]byte, data []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}

			if err := check(); err != nil {
				return err
			}

			want, err := ramProbeCDB(out, data)
			if err != nil || cdb != want {
				return errors.New("SI RAM guard refused unexpected CDB")
			}

			h, err := sgExchange(fd, out, cdb[:], data)
			if err != nil {
				return fmt.Errorf("SI RAM SG_IO: %w", err)
			}

			if err := checkRAMResult(h); err != nil {
				return err
			}

			return check()
		})
		if err != nil {
			return err
		}

		out.Done(messages, "one block of RAM was read, written, read back and restored.")

		return nil
	})
}
