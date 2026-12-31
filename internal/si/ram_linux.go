package si

import (
	"context"
	"errors"
	"fmt"
)

func checkRAMResult(h sgIOHeader) error {
	if h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 || h.info&1 != 0 {
		return fmt.Errorf("SI RAM transport failure (status=%d host=%d driver=%d)", h.status, h.hostStatus, h.driverStatus)
	}
	// The observed BR23 ROM returns the full transfer size as residual for
	// some vendor commands even when all data arrived. RAM readback is
	// independently checked byte-for-byte. INQUIRY never accepts a residual.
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

		fmt.Fprintln(messages, "Verified native Go BR23 volatile RAM read, write, readback and original-byte restoration. No DLL, jump or flash access.")

		return nil
	})
}
