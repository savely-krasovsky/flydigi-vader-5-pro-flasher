package si

// The Windows transport finds the chip through SetupAPI and talks to it with
// SCSI_PASS_THROUGH_DIRECT:
// https://learn.microsoft.com/windows-hardware/drivers/ddi/ntddscsi/ns-ntddscsi-_scsi_pass_through_direct
// https://learn.microsoft.com/windows/win32/api/setupapi/nf-setupapi-setupdigetdeviceinterfacedetailw

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

const (
	br23WindowsID              = "USB\\VID_4C4A&PID_2342"
	ioctlSCSIPassThroughDirect = 0x4d014
	ioctlStorageQueryProperty  = 0x2d1400
)

var (
	diskInterfaceGUID = windows.GUID{
		Data1: 0x53f56307,
		Data2: 0xb6bf,
		Data3: 0x11d0,
		Data4: [8]byte{0x94, 0xf2, 0x00, 0xa0, 0xc9, 0x1e, 0xfb, 0x8b},
	}
	setupAPI                     = windows.NewLazySystemDLL("setupapi.dll")
	procEnumDeviceInterfaces     = setupAPI.NewProc("SetupDiEnumDeviceInterfaces")
	procGetDeviceInterfaceDetail = setupAPI.NewProc("SetupDiGetDeviceInterfaceDetailW")
)

type interfaceData struct {
	size     uint32
	class    windows.GUID
	flags    uint32
	reserved uintptr
}

type disk struct {
	instance, usbParent, location, path string
}

// findBR23USB finds the BR23 device on the port where the controller was
// identified. Drive letters and disk numbers are not searched.
func findBR23USB(location string) (string, map[string]string, error) {
	var instance string

	parents := make(map[string]string)

	err := usb.Each(func(set windows.DevInfo, info *windows.DevInfoData, id string) error {
		if strings.HasPrefix(id, br23WindowsID+"\\") {
			got, err := usb.LocationPath(set, info)
			if err != nil || got != location {
				return nil
			}

			if instance != "" {
				return errors.New("multiple BR23 devices at requested port")
			}

			instance = id
		} else if strings.HasPrefix(id, br23WindowsID+"&MI_") {
			p, err := windows.SetupDiGetDeviceProperty(set, info, &usb.ParentKey)
			if err != nil {
				return err
			}

			s, ok := p.(string)
			if !ok {
				return errors.New("invalid BR23 interface parent")
			}

			parents[id] = strings.ToUpper(s)
		}

		return nil
	})
	if err == nil && instance == "" {
		err = errors.New("no exact BR23 USB device at requested location")
	}

	return instance, parents, err
}

// findLoaderPort returns the port of the only BR23 device.
func findLoaderPort() (string, error) {
	var ports []string

	err := usb.Each(func(set windows.DevInfo, info *windows.DevInfoData, id string) error {
		if !strings.HasPrefix(id, br23WindowsID+"\\") {
			return nil
		}

		port, err := usb.LocationPath(set, info)
		if err != nil {
			return err
		}

		ports = append(ports, port)

		return nil
	})
	if err != nil {
		return "", err
	}

	return onlyLoaderPort(ports)
}

func diskDetail(set windows.DevInfo, index uint32) (windows.DevInfoData, string, error) {
	var info windows.DevInfoData

	id := interfaceData{size: uint32(unsafe.Sizeof(interfaceData{}))}

	r, _, err := procEnumDeviceInterfaces.Call(
		uintptr(set),
		0,
		uintptr(unsafe.Pointer(&diskInterfaceGUID)),
		uintptr(index),
		uintptr(unsafe.Pointer(&id)),
	)
	if r == 0 {
		return info, "", err
	}

	var required uint32

	r, _, err = procGetDeviceInterfaceDetail.Call(
		uintptr(set),
		uintptr(unsafe.Pointer(&id)),
		0,
		0,
		uintptr(unsafe.Pointer(&required)),
		0,
	)
	if r != 0 || !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || required < 8 || required > 65536 {
		return info, "", fmt.Errorf("disk interface detail length: %w", err)
	}

	detail := make([]uint16, (required+1)/2)
	// cbSize of SP_DEVICE_INTERFACE_DETAIL_DATA_W is 8 on 64-bit and 6 on
	// 32-bit. DevicePath starts right after it, at offset 4.
	cbSize := uint32(6)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		cbSize = 8
	}

	*(*uint32)(unsafe.Pointer(&detail[0])) = cbSize
	*(*uint32)(unsafe.Pointer(&info)) = uint32(unsafe.Sizeof(info))
	r, _, err = procGetDeviceInterfaceDetail.Call(
		uintptr(set),
		uintptr(unsafe.Pointer(&id)),
		uintptr(unsafe.Pointer(&detail[0])),
		uintptr(required),
		uintptr(unsafe.Pointer(&required)),
		uintptr(unsafe.Pointer(&info)),
	)
	runtime.KeepAlive(id)
	runtime.KeepAlive(detail)
	runtime.KeepAlive(info)

	if r == 0 {
		return info, "", err
	}

	path := windows.UTF16ToString(detail[2:])
	if path == "" {
		return info, "", errors.New("missing disk device interface path")
	}

	return info, path, nil
}

func findDisk(location string) (disk, error) {
	var found disk

	instance, parents, err := findBR23USB(location)
	if err != nil {
		return found, err
	}

	set, err := windows.SetupDiGetClassDevsEx(&diskInterfaceGUID, "", 0, windows.DIGCF_PRESENT|windows.DIGCF_DEVICEINTERFACE, 0, "")
	if err != nil {
		return found, err
	}
	defer set.Close()

	for i := uint32(0); ; i++ {
		info, path, err := diskDetail(set, i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			break
		}

		if err != nil {
			return found, err
		}

		id, err := set.DeviceInstanceID(&info)
		if err != nil {
			return found, err
		}
		// USBSTOR puts the SCSI vendor and product into the instance ID, so
		// other disks are skipped without opening them.
		id = strings.ToUpper(id)
		if !strings.HasPrefix(id, "USBSTOR\\DISK&VEN_BR23&PROD_UBOOT1.00") {
			continue
		}

		prop, err := windows.SetupDiGetDeviceProperty(set, &info, &usb.ParentKey)
		if err != nil {
			return found, err
		}

		parent, ok := prop.(string)
		if !ok {
			return found, errors.New("invalid storage interface parent")
		}

		parent = strings.ToUpper(parent)

		root := parent
		if p := parents[parent]; p != "" {
			root = p
		}

		if root != instance {
			continue
		}

		if found.path != "" {
			return found, errors.New("multiple matching BR23 disk interfaces")
		}

		found = disk{id, instance, location, path}
	}

	if found.path == "" {
		return found, errors.New("no BR23 UBOOT disk interface bound to requested USB parent")
	}

	return found, nil
}

type sptDirect struct {
	length                                                                uint16
	scsiStatus, pathID, targetID, lun, cdbLength, senseInfoLength, dataIn byte
	transferLength, timeout                                               uint32
	buffer                                                                uintptr
	senseOffset                                                           uint32
	cdb                                                                   [16]byte
}

type sptBuffer struct {
	spt   sptDirect
	sense [64]byte
}

func prefillDirectBuffer(out bool, cdb, data, buf []byte) {
	if out || (!out && len(cdb) == 16 && cdb[0] == 0xfd && cdb[1] == 0x05) {
		copy(buf, data)
	}
}

func diskTransfer(h windows.Handle, out bool, cdb []byte, data []byte, allowVendorResidual bool) error {
	if len(cdb) < 6 || len(cdb) > 16 || len(data) == 0 || len(data) > 512 {
		return errors.New("invalid SI pass-through request")
	}
	// The buffer must be page-aligned and pinned: the request holds a
	// pointer to it.
	storage := make([]byte, len(data)+4095)
	offset := int((-uintptr(unsafe.Pointer(&storage[0]))) & 4095)
	buf := storage[offset : offset+len(data)]

	var pin runtime.Pinner

	pin.Pin(&buf[0])
	defer pin.Unpin()

	mem := uintptr(unsafe.Pointer(&buf[0]))

	// A flash read keeps what the caller put into the buffer, so that bytes
	// the transfer left untouched can be told apart.
	prefillDirectBuffer(out, cdb, data, buf)

	var packet sptBuffer

	p := &packet.spt
	p.length = uint16(unsafe.Sizeof(*p))
	p.cdbLength = byte(len(cdb))
	p.senseInfoLength = 64

	p.dataIn = 1
	if out {
		p.dataIn = 0
	}

	p.transferLength = uint32(len(data))
	p.timeout = 5
	p.buffer = mem
	p.senseOffset = uint32(unsafe.Offsetof(packet.sense))
	copy(p.cdb[:], cdb)

	var returned uint32

	size := uint32(unsafe.Sizeof(packet))
	err := windows.DeviceIoControl(
		h,
		ioctlSCSIPassThroughDirect,
		(*byte)(unsafe.Pointer(&packet)),
		size,
		(*byte)(unsafe.Pointer(&packet)),
		size,
		&returned,
		nil,
	)
	runtime.KeepAlive(packet)
	runtime.KeepAlive(buf)

	if err != nil {
		return fmt.Errorf("SI storage DeviceIoControl: %w", err)
	}

	if returned < uint32(unsafe.Sizeof(packet.spt)) || p.scsiStatus != 0 {
		return fmt.Errorf("SI SCSI result invalid (status %d returned %d)", p.scsiStatus, returned)
	}

	if p.transferLength != uint32(len(data)) && (!allowVendorResidual || p.transferLength != 0) {
		return fmt.Errorf("SI SCSI transfer length %d, expected %d", p.transferLength, len(data))
	}

	if !out {
		copy(data, buf)
	}

	return nil
}

func checkDiskAlignment(h windows.Handle) error {
	// STORAGE_PROPERTY_QUERY{StorageAdapterProperty, PropertyStandardQuery}.
	q := [12]byte{1}

	var (
		b [512]byte
		n uint32
	)

	err := windows.DeviceIoControl(h, ioctlStorageQueryProperty, &q[0], uint32(len(q)), &b[0], uint32(len(b)), &n, nil)
	if err != nil {
		return fmt.Errorf("SI storage alignment query: %w", err)
	}

	if n < 20 || le.Uint32(b[4:8]) < 20 || le.Uint32(b[16:20]) > 4095 {
		return errors.New("unsupported SI storage adapter alignment")
	}

	return nil
}

func withDisk(ctx context.Context, location string, action func(windows.Handle, func() error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return withDiskLocked(ctx, location, action)
}

func withDiskLocked(ctx context.Context, location string, action func(windows.Handle, func() error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	disk, err := findDisk(location)
	if err != nil {
		return err
	}

	check := func() error {
		now, err := findDisk(location)
		if err != nil {
			return err
		}

		if now != disk {
			return errors.New("BR23 disk interface or USB parent changed")
		}

		return nil
	}

	var h windows.Handle

	readyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	err = waitReady(readyCtx, 4, 500*time.Millisecond, func() error {
		path, err := windows.UTF16PtrFromString(disk.path)
		if err != nil {
			return err
		}

		local, err := windows.CreateFile(
			path,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
			nil,
			windows.OPEN_EXISTING,
			0,
			0,
		)
		if err != nil {
			return fmt.Errorf("open the BR23 disk (administrator rights may be needed): %w", err)
		}

		keep := false
		defer func() {
			if !keep {
				windows.CloseHandle(local)
			}
		}()

		if err = check(); err != nil {
			return fmt.Errorf("BR23 attachment check failed: %v", err)
		}

		if err = checkDiskAlignment(local); err != nil {
			return err
		}

		data := make([]byte, 36)
		if err = diskTransfer(local, false, []byte{0x12, 0, 0, 0, 36, 0}, data, false); err != nil {
			return err
		}

		if data[0]&0x1f != 0 || strings.TrimSpace(string(data[8:16])) != "BR23" || strings.TrimSpace(string(data[16:32])) != "UBOOT1.00" {
			return errors.New("unexpected SI SCSI INQUIRY")
		}

		if err = check(); err != nil {
			return fmt.Errorf("BR23 attachment check failed: %v", err)
		}

		if err = readyCtx.Err(); err != nil {
			return err
		}

		h = local
		keep = true

		return nil
	}, transientStorageError, check)
	if err != nil {
		return err
	}

	defer windows.CloseHandle(h)

	fmt.Fprintf(messages, "BR23 UBOOT1.00 at %s, INQUIRY verified.\n", location)

	return action(h, check)
}

// transientStorageError tells whether err is ERROR_GEN_FAILURE (31) or
// ERROR_NOT_READY (21), the two errors a read may be repeated after.
func transientStorageError(err error) bool {
	return errors.Is(err, windows.ERROR_GEN_FAILURE) || errors.Is(err, windows.ERROR_NOT_READY)
}

func retryablePrewriteRead(err error) bool { return transientStorageError(err) }

const (
	transferAttempts = 4
	transferPause    = 200 * time.Millisecond
)

// repeatable names the flash commands that may be sent again: a read changes
// nothing, a sector erased twice is as blank, and a page programmed twice
// with the same bytes holds those bytes. The write plan reads every erased
// sector and every programmed page back either way.
func repeatable(out bool, op uint16) string {
	switch {
	case !out && op == opFlashRead:
		return "read"
	case !out && op == opErase:
		return "erase"
	case out && op == opProgram:
		return "program"
	}

	return ""
}

// repeatTransfer runs one flash command and repeats it after a transient
// error. Windows fails single transfers to the loader now and then, mostly
// in the first second after the disk appears, and the loader answers again
// afterwards. since is the time the device has been open, for the message.
func repeatTransfer(
	ctx context.Context,
	name string,
	address uint32,
	since time.Duration,
	transfer, check func() error,
) error {
	for attempt := 1; ; attempt++ {
		err := transfer()
		if err == nil || !transientStorageError(err) || attempt == transferAttempts {
			return err
		}

		fmt.Fprintf(
			messages,
			"SI %s at %#x failed %.1f s after the start (%v). Repeating it.\n",
			name,
			address,
			since.Seconds(),
			err,
		)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(transferPause):
		}

		if err := check(); err != nil {
			return err
		}
	}
}

func withDevice(ctx context.Context, location string, action deviceAction) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return withDeviceLocked(ctx, location, action)
}

func withDeviceLocked(ctx context.Context, location string, action deviceAction) error {
	return withDiskLocked(ctx, location, func(h windows.Handle, check func() error) error {
		enabled := false
		opened := time.Now()
		xfer := func(ctx context.Context, out bool, cdb [16]byte, data []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}

			if err := check(); err != nil {
				return err
			}

			if err := validateCommand(out, cdb, data, enabled); err != nil {
				return err
			}

			transfer := func() error { return diskTransfer(h, out, cdb[:], data, true) }
			if name := repeatable(out, binary.BigEndian.Uint16(cdb[:2])); name != "" {
				address := binary.BigEndian.Uint32(cdb[2:6])
				if err := repeatTransfer(ctx, name, address, time.Since(opened), transfer, check); err != nil {
					return err
				}
			} else if err := transfer(); err != nil {
				return err
			}

			return check()
		}

		return action(xfer, func(v bool) { enabled = v }, check)
	})
}

// ProbeLoader checks that a BR23 loader answers.
func ProbeLoader(ctx context.Context, location string) error {
	return withDisk(ctx, location, func(windows.Handle, func() error) error { return nil })
}

// ProbeRAM writes, reads and restores one block of RAM.
func ProbeRAM(ctx context.Context, location string) error {
	return withDevice(ctx, location, func(xfer exchange, _ func(bool), _ func() error) error {
		if err := verifyRAM(ctx, xfer); err != nil {
			return err
		}

		fmt.Fprintln(messages, "BR23 RAM read, written, read back and restored.")

		return nil
	})
}

// ResetLoader restarts the firmware from a running loader.
func ResetLoader(ctx context.Context, location string) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return restartOutcome(resetLoaderLocked(ctx, location))
}

func resetLoaderLocked(ctx context.Context, location string) error {
	return withDiskLocked(ctx, location, func(h windows.Handle, check func() error) error {
		reply := make([]byte, 16)

		cdb := loaderCDB(opNORIdentity, 0, 0, nil)
		if err := diskTransfer(h, false, cdb[:], reply, true); err != nil {
			return err
		}

		if err := validateNORIdentity(reply); err != nil {
			return fmt.Errorf("%w; this is not the expected SI loader, no restart was requested", err)
		}

		if err := check(); err != nil {
			return err
		}

		cdb = loaderCDB(opBufferSize, 0, 0, nil)
		if err := diskTransfer(h, false, cdb[:], reply, true); err != nil {
			return err
		}

		if !bytes.Equal(reply[:2], []byte{0xfc, 0x14}) {
			return errors.New("unexpected SI loader buffer response")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		cdb = loaderCDB(opRunApp, 1, 0, nil)

		fmt.Fprintln(messages, "Asking the SI loader to start the firmware.")

		if err := diskTransfer(h, false, cdb[:], reply, true); err != nil {
			return &restartInterrupted{err}
		}

		return nil
	})
}
