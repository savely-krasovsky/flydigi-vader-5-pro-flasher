package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

const (
	siLoaderUSB = "4c4a:2342"
	// Linux UAPI <scsi/sg.h>: SG_IO, SG_DXFER_FROM_DEV and SG_DXFER_TO_DEV.
	siSGIO               = 0x2285
	siSGFromDevice int32 = -3
	siSGToDevice   int32 = -2
)

type siSG struct {
	name, location, devnum, sysDevice, dev string
}

func nearestUSBDevice(path string) (string, error) {
	for p := path; p != filepath.Dir(p); p = filepath.Dir(p) {
		b, err := os.ReadFile(filepath.Join(p, "uevent"))
		if err == nil && bytes.Contains(append([]byte("\n"), b...), []byte("\nDEVTYPE=usb_device\n")) {
			return p, nil
		}
	}

	return "", errors.New("SCSI node has no USB device parent")
}

// Select only the BR23 SCSI generic node at the previously inspected physical
// USB port. Never fall back to another port, a block device or the first disk.
func findSISG(location, sgRoot string) (siSG, error) {
	var out siSG

	location, err := filepath.EvalSymlinks(location)
	if err != nil {
		return out, err
	}

	id, devnum, err := usb.Numbers(location)
	if err != nil {
		return out, err
	}

	if id != siLoaderUSB {
		return out, fmt.Errorf("expected SI loader %s at the specified port, got %s", siLoaderUSB, id)
	}

	entries, err := os.ReadDir(sgRoot)
	if err != nil {
		return out, err
	}

	for _, ent := range entries {
		name := ent.Name()

		if !strings.HasPrefix(name, "sg") {
			continue
		}

		if _, err := strconv.ParseUint(name[2:], 10, 32); err != nil {
			continue
		}

		path, err := filepath.EvalSymlinks(filepath.Join(sgRoot, name, "device"))
		if err != nil {
			continue
		}

		parent, err := nearestUSBDevice(path)
		if err != nil || parent != location {
			continue
		}

		vendor, err := usb.Attribute(path, "vendor")
		if err != nil {
			return out, err
		}

		model, err := usb.Attribute(path, "model")
		if err != nil {
			return out, err
		}

		if vendor != "BR23" || model != "UBOOT1.00" || out.name != "" {
			return siSG{}, errors.New("unexpected or multiple SCSI devices for SI loader port")
		}

		dev, err := usb.Attribute(filepath.Join(sgRoot, name), "dev")
		if err != nil {
			return siSG{}, err
		}

		out = siSG{name, location, devnum, path, dev}
	}

	if out.name == "" {
		return out, errors.New("no BR23 SCSI generic device at the specified port")
	}

	return out, nil
}

// Linux UAPI sg_io_hdr_t. Pointers are native-width on supported architectures.
// This operation is intentionally restricted to standard SCSI INQUIRY.
type siSGIOHeader struct {
	interfaceID, direction                        int32
	cmdLen, maxSense                              byte
	iovecCount                                    uint16
	transferLen                                   uint32
	data, command, sense                          unsafe.Pointer
	timeout, flags                                uint32
	packID                                        int32
	user                                          unsafe.Pointer
	status, maskedStatus, messageStatus, senseLen byte
	hostStatus, driverStatus                      uint16
	residual                                      int32
	duration, info                                uint32
}

// Keep the Linux transfer direction and CDB construction independently testable.
func newSIInquiryHeader(data, sense []byte, cmd *[6]byte) siSGIOHeader {
	return siSGIOHeader{
		interfaceID: 'S', direction: siSGFromDevice, cmdLen: byte(len(cmd)), maxSense: byte(len(sense)),
		transferLen: uint32(len(data)), data: unsafe.Pointer(unsafe.SliceData(data)),
		command: unsafe.Pointer(&cmd[0]), sense: unsafe.Pointer(unsafe.SliceData(sense)), timeout: 5000,
	}
}

// siSGExchange runs one SG_IO request with a five-second limit and returns
// the completed header. The caller judges the status and the residual.
func siSGExchange(fd int, out bool, cdb, data []byte) (siSGIOHeader, error) {
	dir := siSGFromDevice
	if out {
		dir = siSGToDevice
	}

	sense := make([]byte, 64)
	h := siSGIOHeader{
		interfaceID: 'S', direction: dir, cmdLen: byte(len(cdb)), maxSense: byte(len(sense)),
		transferLen: uint32(len(data)), data: unsafe.Pointer(unsafe.SliceData(data)),
		command: unsafe.Pointer(unsafe.SliceData(cdb)), sense: unsafe.Pointer(unsafe.SliceData(sense)), timeout: 5000,
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), siSGIO, uintptr(unsafe.Pointer(&h)))

	runtime.KeepAlive(data)
	runtime.KeepAlive(cdb)
	runtime.KeepAlive(sense)

	if errno != 0 {
		return h, errno
	}

	return h, nil
}

func checkSIInquiry(b []byte, h siSGIOHeader) error {
	if h.status != 0 || h.hostStatus != 0 || h.driverStatus != 0 || h.info&1 != 0 || h.residual != 0 {
		return fmt.Errorf("SI INQUIRY incomplete or failed (status=%d host=%d driver=%d resid=%d)", h.status, h.hostStatus, h.driverStatus, h.residual)
	}

	if len(b) != 36 || b[0]&0x1f != 0 || strings.TrimSpace(string(b[8:16])) != "BR23" ||
		strings.TrimSpace(string(b[16:32])) != "UBOOT1.00" {
		return errors.New("unexpected SI SCSI INQUIRY identity")
	}

	return nil
}

func probeSILoader(ctx context.Context, location string) error {
	return withSILoader(ctx, location, false, nil)
}

func withSILoader(ctx context.Context, location string, writeRAM bool, action func(int, func() error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return withSILoaderLocked(ctx, location, writeRAM, action)
}

func withSILoaderLocked(ctx context.Context, location string, writeRAM bool, action func(int, func() error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	location, err := filepath.EvalSymlinks(location)
	if err != nil {
		return err
	}

	if !strings.HasPrefix(location, "/sys/devices/") {
		return errors.New("expected a physical USB sysfs port from inspect")
	}

	const sgRoot = "/sys/class/scsi_generic"

	d, err := findSISG(location, sgRoot)
	if err != nil {
		return err
	}

	flags := unix.O_RDONLY
	if writeRAM {
		flags = unix.O_RDWR
	}

	fd, err := unix.Open(filepath.Join("/dev", d.name), flags|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open SI SCSI generic device: %w", err)
	}
	defer unix.Close(fd)

	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}

	if stat.Mode&unix.S_IFMT != unix.S_IFCHR || d.dev != fmt.Sprintf("%d:%d", unix.Major(uint64(stat.Rdev)), unix.Minor(uint64(stat.Rdev))) {
		return errors.New("SI SCSI node identity changed")
	}

	check := func() error {
		now, err := findSISG(location, sgRoot)
		if err != nil {
			return err
		}

		if now != d {
			return errors.New("SI loader USB attachment changed")
		}

		return nil
	}
	if err := check(); err != nil {
		return err
	}

	data := make([]byte, 36)
	sense := make([]byte, 64)
	cmd := [6]byte{0x12, 0, 0, 0, 36, 0}

	h := newSIInquiryHeader(data, sense, &cmd)
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), siSGIO, uintptr(unsafe.Pointer(&h)))

	runtime.KeepAlive(data)
	runtime.KeepAlive(cmd)
	runtime.KeepAlive(sense)

	if errno != 0 {
		return fmt.Errorf("SI SG_IO INQUIRY: %w", errno)
	}

	if err := checkSIInquiry(data, h); err != nil {
		return err
	}

	if err := check(); err != nil {
		return err
	}

	fmt.Printf("BR23 UBOOT1.00 at %s (%s), INQUIRY verified.\n", location, d.name)

	if action != nil {
		return action(fd, check)
	}

	return ctx.Err()
}
