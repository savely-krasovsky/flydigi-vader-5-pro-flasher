package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Reset is separate from all read/erase/program paths. Only the exact public
// RAM loader's known NOR identity and USB buffer are accepted before RUN_APP.
// A disappearing USB device is an expected possibility, not proof of success.
func resetSIOpenLoader(ctx context.Context, location string) error {
	release, err := lockDevice()
	if err != nil {
		return err
	}
	defer release()

	return resetSIOpenLoaderLocked(ctx, location)
}

func resetSIOpenLoaderLocked(ctx context.Context, location string) error {
	return withSILoaderLocked(ctx, location, true, func(fd int, check func() error) error {
		xfer := siOpenTransport(fd, check, nil)

		r := make([]byte, 16)
		if err := xfer(ctx, false, siOpenCDB(0xfc0a, 0, 0, nil), r); err != nil {
			return err
		}

		if !bytes.Equal(r[:2], []byte{0xfc, 0x0a}) || r[2] != 3 || le.Uint32(r[4:8]) != 0xcd7113 {
			return errors.New("not the verified running BR23 RAM loader; no reset sent")
		}

		if err := xfer(ctx, false, siOpenCDB(0xfc14, 0, 0, nil), r); err != nil {
			return err
		}

		if !bytes.Equal(r[:2], []byte{0xfc, 0x14}) {
			return errors.New("unexpected loader response; no reset sent")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		c := siOpenCDB(0xfc0c, 1, 0, nil)
		sense := make([]byte, 64)
		h := siSGIOHeader{interfaceID: 'S', direction: siSGFromDevice, cmdLen: 16, maxSense: 64, transferLen: 16, data: unsafe.Pointer(&r[0]), command: unsafe.Pointer(&c[0]), sense: unsafe.Pointer(&sense[0]), timeout: 5000}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), 0x2285, uintptr(unsafe.Pointer(&h)))

		runtime.KeepAlive(r)
		runtime.KeepAlive(c)
		runtime.KeepAlive(sense)
		fmt.Println("Requested the public BR23 loader to run its existing app; no flash write. Verify USB re-enumeration and version.")

		if errno != 0 || h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 {
			return fmt.Errorf("reset response interrupted: errno %v, status %d host %d driver %d; do not retry before checking USB", errno, h.status, h.hostStatus, h.driverStatus)
		}

		return nil
	})
}
