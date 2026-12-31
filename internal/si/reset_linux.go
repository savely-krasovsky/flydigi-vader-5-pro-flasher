package si

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// ResetLoader restarts the firmware from a running loader. The chip may drop
// off USB before it answers, which is not a sign of success.
func ResetLoader(ctx context.Context, location string) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return resetLoaderLocked(ctx, location)
}

func resetLoaderLocked(ctx context.Context, location string) error {
	return withLoaderLocked(ctx, location, true, func(fd int, check func() error) error {
		xfer := sgTransport(fd, check, nil)

		reply := make([]byte, 16)
		if err := xfer(ctx, false, loaderCDB(opNORIdentity, 0, 0, nil), reply); err != nil {
			return err
		}

		if err := validateNORIdentity(reply); err != nil {
			return fmt.Errorf("%w; this is not the expected SI loader, no restart was requested", err)
		}

		if err := xfer(ctx, false, loaderCDB(opBufferSize, 0, 0, nil), reply); err != nil {
			return err
		}

		if !bytes.Equal(reply[:2], []byte{0xfc, 0x14}) {
			return errors.New("unexpected loader reply; no restart was requested")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		cdb := loaderCDB(opRunApp, 1, 0, nil)
		h, err := sgExchange(fd, false, cdb[:], reply)

		fmt.Fprintln(messages, "Asked the SI loader to start the firmware.")

		if err != nil || h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 {
			return fmt.Errorf(
				"the restart request was interrupted: %v, status %d host %d driver %d",
				err,
				h.status,
				h.hostStatus,
				h.driverStatus,
			)
		}

		return nil
	})
}
