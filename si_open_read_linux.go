package main

import (
	"context"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func withSIOpenDevice(ctx context.Context, location string, action func(siReadOnlyExchange, func(bool), func() error) error) error {
	release, err := lockDevice()
	if err != nil {
		return err
	}
	defer release()

	return withSIOpenDeviceLocked(ctx, location, action)
}

func withSIOpenDeviceLocked(ctx context.Context, location string, action func(siReadOnlyExchange, func(bool), func() error) error) error {
	return withSILoaderLocked(ctx, location, true, func(fd int, check func() error) error {
		enabled := false
		return action(siOpenTransport(fd, check, &enabled), func(v bool) { enabled = v }, check)
	})
}

func siOpenTransport(fd int, check func() error, writes *bool) siReadOnlyExchange {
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

		dir := siSGFromDevice
		if out {
			dir = -2
		}

		sense := make([]byte, 64)
		h := siSGIOHeader{
			interfaceID: 'S', direction: dir, cmdLen: 16, maxSense: byte(len(sense)),
			transferLen: uint32(len(data)), data: unsafe.Pointer(&data[0]), command: unsafe.Pointer(&cdb[0]),
			sense: unsafe.Pointer(&sense[0]), timeout: 5000,
		}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), 0x2285, uintptr(unsafe.Pointer(&h)))

		runtime.KeepAlive(data)
		runtime.KeepAlive(cdb)
		runtime.KeepAlive(sense)

		if errno != 0 {
			return fmt.Errorf("SI SG_IO: %w", errno)
		}

		if h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 || h.info&1 != 0 ||
			(h.residual != 0 && h.residual != int32(len(data))) {
			return fmt.Errorf("SI transport failure: status %d host %d driver %d resid %d", h.status, h.hostStatus, h.driverStatus, h.residual)
		}

		return check()
	}
}
