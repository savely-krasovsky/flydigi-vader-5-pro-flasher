package main

import (
	"context"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

func withSIOpenDevice(ctx context.Context, location string, action func(siExchange, func(bool), func() error) error) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return withSIOpenDeviceLocked(ctx, location, action)
}

func withSIOpenDeviceLocked(ctx context.Context, location string, action func(siExchange, func(bool), func() error) error) error {
	return withSILoaderLocked(ctx, location, true, func(fd int, check func() error) error {
		enabled := false
		return action(siOpenTransport(fd, check, &enabled), func(v bool) { enabled = v }, check)
	})
}

func siOpenTransport(fd int, check func() error, writes *bool) siExchange {
	return func(ctx context.Context, out bool, cdb [16]byte, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		if err := validateSIOpenCommand(out, cdb, data, writes != nil && *writes); err != nil {
			return err
		}

		h, err := siSGExchange(fd, out, cdb[:], data)
		if err != nil {
			return fmt.Errorf("SI SG_IO: %w", err)
		}

		// The BR23 loader reports the full length as residual for some vendor
		// commands even when all data arrived. Every caller therefore checks
		// the reply itself: an echoed opcode or a byte-for-byte readback.
		if h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 || h.info&1 != 0 ||
			(h.residual != 0 && h.residual != int32(len(data))) {
			return fmt.Errorf("SI transport failure: status %d host %d driver %d resid %d", h.status, h.hostStatus, h.driverStatus, h.residual)
		}

		return check()
	}
}
