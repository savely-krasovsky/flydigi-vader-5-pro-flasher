package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The kernel HID driver needs an interrupt endpoint, which the loader lacks.
// There is no hidraw node, so use control transfers through usbfs.
const (
	usbfsClaimInterface = 0x8004550f // _IOR('U', 15, unsigned int)
	usbfsReset          = 0x5514     // _IO('U', 20)

	usbTimeout = 5 * time.Second
)

// usbControl is struct usbdevfs_ctrltransfer.
type usbControl struct {
	requestType, request byte
	value, index, length uint16
	timeout              uint32
	data                 unsafe.Pointer
}

type usbNode struct {
	fd     int
	devnum string
}

func usbAttribute(location, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(location, name))
	return strings.TrimSpace(string(b)), err
}

func usbNumbers(location string) (id, devnum string, err error) {
	var v [3]string
	for i, name := range []string{"idVendor", "idProduct", "devnum"} {
		if v[i], err = usbAttribute(location, name); err != nil {
			return "", "", err
		}
	}

	return v[0] + ":" + v[1], v[2], nil
}

// openUSB opens the device with the given ID at a sysfs location.
func openUSB(location, id string) (*usbNode, error) {
	found, devnum, err := usbNumbers(location)
	if err != nil {
		return nil, err
	}

	if found != id {
		return nil, fmt.Errorf("found USB device %s, expected %s", found, id)
	}

	bus, err := usbAttribute(location, "busnum")
	if err != nil {
		return nil, err
	}

	b, err := strconv.Atoi(bus)
	if err != nil {
		return nil, err
	}

	d, err := strconv.Atoi(devnum)
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/dev/bus/usb/%03d/%03d", b, d)

	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		err = &os.PathError{Op: "open", Path: path, Err: err}
		if errors.Is(err, os.ErrPermission) {
			err = fmt.Errorf("%w (%s)", err, permissionHint)
		}

		return nil, err
	}

	n := &usbNode{fd, devnum}

	// The device could have been replaced before the open.
	if !n.current(location, id) {
		n.Close()
		return nil, errors.New("USB device changed while opening")
	}

	return n, nil
}

func (n *usbNode) current(location, id string) bool {
	found, devnum, err := usbNumbers(location)
	return err == nil && found == id && devnum == n.devnum
}

func (n *usbNode) Close() error { return unix.Close(n.fd) }

func (n *usbNode) ioctl(request uintptr, arg unsafe.Pointer) (int, error) {
	r, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(n.fd), request, uintptr(arg))
	if errno != 0 {
		return 0, errno
	}

	return int(r), nil
}

func (n *usbNode) control(requestType, request byte, value uint16, data []byte, timeout time.Duration) (int, error) {
	t := usbControl{requestType, request, value, 0, uint16(len(data)), uint32(timeout.Milliseconds()), unsafe.Pointer(unsafe.SliceData(data))}

	// _IOWR('U', 0, struct usbdevfs_ctrltransfer)
	return n.ioctl(3<<30|unsafe.Sizeof(t)<<16|'U'<<8, unsafe.Pointer(&t))
}

func (n *usbNode) SendFeatureReport(p []byte) error {
	b := make([]byte, loaderReportSize)
	copy(b, p)

	sent, err := n.control(0x21, 9, 0x0300|uint16(p[0]), b, usbTimeout)
	if err == nil && sent != len(b) {
		err = fmt.Errorf("incomplete feature report (%d of %d bytes)", sent, len(b))
	}

	return err
}

func (n *usbNode) GetFeatureReport(p []byte) (int, error) {
	return n.control(0xa1, 1, 0x0300|uint16(p[0]), p, usbTimeout)
}

// verifyLoader compares all descriptors before the first feature report.
func (n *usbNode) verifyLoader() error {
	for _, d := range []struct {
		requestType, kind byte
		want              []byte
	}{{0x80, 1, loaderDevice}, {0x80, 2, loaderConfig}, {0x81, 0x22, loaderDescriptor}} {
		if d.kind == 0x22 {
			var number uint32
			if _, err := n.ioctl(usbfsClaimInterface, unsafe.Pointer(&number)); err != nil {
				return fmt.Errorf("claim loader interface: %w", err)
			}
		}

		b := make([]byte, len(d.want))

		size, err := n.control(d.requestType, 6, uint16(d.kind)<<8, b, usbTimeout)
		if err != nil {
			return fmt.Errorf("loader descriptor 0x%02x: %w", d.kind, err)
		}

		if !bytes.Equal(b[:size], d.want) {
			return fmt.Errorf("unexpected loader descriptor 0x%02x", d.kind)
		}
	}

	return nil
}

type usbWaiter struct {
	location string
	normal   *usbNode
}

var (
	normalUSB = fmt.Sprintf("%04x:%04x", vendorID, productID)
	loaderUSB = fmt.Sprintf("%04x:%04x", loaderVendorID, loaderProductID)
)

// prepareLoader also finds missing usbfs permissions before the mode change.
func prepareLoader(a attachment) (loaderWaiter, error) {
	n, err := openUSB(a.location, normalUSB)
	if err != nil {
		return nil, err
	}

	return &usbWaiter{a.location, n}, nil
}

func (w *usbWaiter) Close() error { return w.normal.Close() }

func (w *usbWaiter) find() (loader, error) {
	id, _, err := usbNumbers(w.location)
	if err != nil || id != loaderUSB {
		return nil, errLoaderAbsent
	}

	n, err := openUSB(w.location, loaderUSB)
	if err != nil {
		return nil, err
	}

	if err := n.verifyLoader(); err != nil {
		n.Close()
		return nil, err
	}

	return n, nil
}

func (w *usbWaiter) wait(ctx context.Context) (loader, error) {
	l, err := pollLoader(ctx, 10*time.Second, w.find)
	if err == nil || !errors.Is(err, errLoaderAbsent) {
		return l, err
	}

	if err := w.resetStale(); err != nil {
		return nil, err
	}

	return pollLoader(ctx, 10*time.Second, w.find)
}

// resetStale handles a hub that missed the switch from the radio chip to the
// loader. Linux then keeps the old device, which no longer answers. The open
// file refers to that device and cannot reset a replacement.
func (w *usbWaiter) resetStale() error {
	if !w.normal.current(w.location, normalUSB) {
		return nil
	}

	_, err := w.normal.control(0x80, 6, 0x0100, make([]byte, 18), 500*time.Millisecond)

	switch {
	case err == nil:
		return errors.New("controller is still in normal mode")
	case errors.Is(err, unix.ENODEV), errors.Is(err, unix.ESHUTDOWN):
		return nil // It has just disconnected.
	case !errors.Is(err, unix.ETIMEDOUT) && !errors.Is(err, unix.EPROTO):
		return fmt.Errorf("check the old USB device: %w", err)
	}

	if _, err := w.normal.ioctl(usbfsReset, nil); err != nil && !errors.Is(err, unix.ENODEV) {
		return fmt.Errorf("reset USB port: %w", err)
	}

	return nil
}
