package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func checkSIRAMResult(h siSGIOHeader) error {
	if h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 || h.info&1 != 0 {
		return fmt.Errorf("SI RAM transport failure (status=%d host=%d driver=%d)", h.status, h.hostStatus, h.driverStatus)
	}
	// The observed BR23 ROM returns the full transfer size as residual for
	// some vendor commands even when all data arrived. RAM readback is
	// independently checked byte-for-byte; never extend this quirk to other
	// chips or to INQUIRY, erase, flash-program, or unverified operations.
	if h.residual != 0 && h.residual != siRAMProbeSize {
		return errors.New("unexpected SI RAM transfer residual")
	}

	return nil
}

func probeSIRAM(ctx context.Context, location string) error {
	return withSILoader(ctx, location, true, func(fd int, check func() error) error {
		err := verifySIRAM(ctx, func(ctx context.Context, out bool, cdb [16]byte, data []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}

			if err := check(); err != nil {
				return err
			}

			want, err := siRAMProbeCDB(out, data)
			if err != nil || cdb != want {
				return errors.New("SI RAM guard refused unexpected CDB")
			}

			direction := siSGFromDevice
			if out {
				direction = -2 // SG_DXFER_TO_DEV
			}

			sense := make([]byte, 64)
			h := siSGIOHeader{
				interfaceID: 'S', direction: direction, cmdLen: 16, maxSense: byte(len(sense)),
				transferLen: siRAMProbeSize, data: unsafe.Pointer(&data[0]), command: unsafe.Pointer(&cdb[0]),
				sense: unsafe.Pointer(&sense[0]), timeout: 5000,
			}
			_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), 0x2285, uintptr(unsafe.Pointer(&h)))

			runtime.KeepAlive(data)
			runtime.KeepAlive(cdb)
			runtime.KeepAlive(sense)

			if errno != 0 {
				return fmt.Errorf("SI RAM SG_IO: %w", errno)
			}

			if err := checkSIRAMResult(h); err != nil {
				return err
			}

			return check()
		})
		if err != nil {
			return err
		}

		fmt.Println("Verified native Go BR23 volatile RAM read, write, readback and original-byte restoration. No DLL, jump or flash access.")

		return nil
	})
}
