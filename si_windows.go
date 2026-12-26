package main

// Windows transport uses OS SetupAPI/DeviceIoControl, not vendor DLLs.
// Hardware validation is still required. Microsoft explicitly documents
// SCSI_PASS_THROUGH_DIRECT and device-interface enumeration:
// https://learn.microsoft.com/windows-hardware/drivers/ddi/ntddscsi/ns-ntddscsi-_scsi_pass_through_direct
// https://learn.microsoft.com/windows/win32/api/setupapi/nf-setupapi-setupdigetdeviceinterfacedetailw

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

const br23WindowsID = "USB\\VID_4C4A&PID_2342"
const ioctlSCSIPassThroughDirect = 0x4d014
const ioctlStorageQueryProperty = 0x2d1400

var diskInterfaceGUID = windows.GUID{Data1: 0x53f56307, Data2: 0xb6bf, Data3: 0x11d0, Data4: [8]byte{0x94, 0xf2, 0x00, 0xa0, 0xc9, 0x1e, 0xfb, 0x8b}}
var siSetupAPI = windows.NewLazySystemDLL("setupapi.dll")
var siEnumInterface = siSetupAPI.NewProc("SetupDiEnumDeviceInterfaces")
var siInterfaceDetail = siSetupAPI.NewProc("SetupDiGetDeviceInterfaceDetailW")

type siInterfaceData struct {
	size     uint32
	class    windows.GUID
	flags    uint32
	reserved uintptr
}

type siWindowsDisk struct {
	instance, usbParent, location, path string
}

// Locate exactly the BR23 USB device at the port reported by normal F5
// inspect. Never search arbitrary physical drive numbers or drive letters.
func siWindowsUSB(location string) (string, map[string]string, error) {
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

func siDiskDetail(set windows.DevInfo, index uint32) (windows.DevInfoData, string, error) {
	var info windows.DevInfoData

	id := siInterfaceData{size: uint32(unsafe.Sizeof(siInterfaceData{}))}

	r, _, e := siEnumInterface.Call(uintptr(set), 0, uintptr(unsafe.Pointer(&diskInterfaceGUID)), uintptr(index), uintptr(unsafe.Pointer(&id)))
	if r == 0 {
		return info, "", e
	}

	var required uint32

	r, _, e = siInterfaceDetail.Call(uintptr(set), uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&required)), 0)
	if r != 0 || !errors.Is(e, windows.ERROR_INSUFFICIENT_BUFFER) || required < 8 || required > 65536 {
		return info, "", fmt.Errorf("disk interface detail length: %w", e)
	}

	detail := make([]uint16, (required+1)/2)
	// SP_DEVICE_INTERFACE_DETAIL_DATA_W cbSize is 8 on 64-bit, 6 on 32-bit.
	// DevicePath itself starts immediately after the DWORD (offset 4).
	cbSize := uint32(6)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		cbSize = 8
	}

	*(*uint32)(unsafe.Pointer(&detail[0])) = cbSize
	*(*uint32)(unsafe.Pointer(&info)) = uint32(unsafe.Sizeof(info))
	r, _, e = siInterfaceDetail.Call(uintptr(set), uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&detail[0])), uintptr(required), uintptr(unsafe.Pointer(&required)), uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(id)
	runtime.KeepAlive(detail)
	runtime.KeepAlive(info)

	if r == 0 {
		return info, "", e
	}

	path := windows.UTF16ToString(detail[2:])
	if path == "" {
		return info, "", errors.New("missing disk device interface path")
	}

	return info, path, nil
}

func findSIWindowsDisk(location string) (siWindowsDisk, error) {
	var found siWindowsDisk

	instance, parents, err := siWindowsUSB(location)
	if err != nil {
		return found, err
	}

	set, err := windows.SetupDiGetClassDevsEx(&diskInterfaceGUID, "", 0, windows.DIGCF_PRESENT|windows.DIGCF_DEVICEINTERFACE, 0, "")
	if err != nil {
		return found, err
	}
	defer set.Close()

	for i := uint32(0); ; i++ {
		info, path, err := siDiskDetail(set, i)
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
		// Avoid opening unrelated disks. USBSTOR reports the SCSI inquiry
		// vendor and product in its instance ID, which is an additional guard.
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

		found = siWindowsDisk{id, instance, location, path}
	}

	if found.path == "" {
		return found, errors.New("no BR23 UBOOT disk interface bound to requested USB parent")
	}

	return found, nil
}

type siSPTDirect struct {
	length                                                                uint16
	scsiStatus, pathID, targetID, lun, cdbLength, senseInfoLength, dataIn byte
	transferLength, timeout                                               uint32
	buffer                                                                uintptr
	senseOffset                                                           uint32
	cdb                                                                   [16]byte
}
type siSPTBuffer struct {
	spt   siSPTDirect
	sense [64]byte
}

func prefillSIWindowsDirectBuffer(out bool, cdb, data, buf []byte) {
	if out || (!out && len(cdb) == 16 && cdb[0] == 0xfd && cdb[1] == 0x05) {
		copy(buf, data)
	}
}

func siWindowsTransfer(h windows.Handle, out bool, cdb []byte, data []byte, allowVendorResidual bool) error {
	if len(cdb) < 6 || len(cdb) > 16 || len(data) == 0 || len(data) > 512 {
		return errors.New("invalid SI pass-through request")
	}
	// Page align a Go buffer via a slice offset and pin it for the direct
	// DeviceIoControl operation (the pointer is embedded in the C struct).
	storage := make([]byte, len(data)+4095)
	offset := int((-uintptr(unsafe.Pointer(&storage[0]))) & 4095)
	buf := storage[offset : offset+len(data)]

	var pin runtime.Pinner

	pin.Pin(&buf[0])
	defer pin.Unpin()

	mem := uintptr(unsafe.Pointer(&buf[0]))

	// Preserve caller flash-read prefill in the aligned direct buffer.
	// Existing zero-initialized flash reads are unchanged; standalone
	// backup supplies differing canaries to detect residual/no-data.
	prefillSIWindowsDirectBuffer(out, cdb, data, buf)

	var packet siSPTBuffer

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
	err := windows.DeviceIoControl(h, ioctlSCSIPassThroughDirect, (*byte)(unsafe.Pointer(&packet)), size, (*byte)(unsafe.Pointer(&packet)), size, &returned, nil)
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

func checkSIWindowsAlignment(h windows.Handle) error {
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

func withSIWindowsDisk(ctx context.Context, location string, action func(windows.Handle, func() error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return withSIWindowsDiskLocked(ctx, location, action)
}

func withSIWindowsDiskLocked(ctx context.Context, location string, action func(windows.Handle, func() error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	d, err := findSIWindowsDisk(location)
	if err != nil {
		return err
	}

	check := func() error {
		now, err := findSIWindowsDisk(location)
		if err != nil {
			return err
		}

		if now != d {
			return errors.New("BR23 disk interface or USB parent changed")
		}

		return nil
	}

	var h windows.Handle

	readyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	err = siWaitReady(readyCtx, 4, 500*time.Millisecond, func() error {
		path, e := windows.UTF16PtrFromString(d.path)
		if e != nil {
			return e
		}

		local, e := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if e != nil {
			return fmt.Errorf("open exact BR23 disk interface (administrator access may be required): %w", e)
		}

		keep := false
		defer func() {
			if !keep {
				windows.CloseHandle(local)
			}
		}()

		if e = check(); e != nil {
			return fmt.Errorf("BR23 attachment check failed: %v", e)
		}

		if e = checkSIWindowsAlignment(local); e != nil {
			return e
		}

		data := make([]byte, 36)
		if e = siWindowsTransfer(local, false, []byte{0x12, 0, 0, 0, 36, 0}, data, false); e != nil {
			return e
		}

		if data[0]&0x1f != 0 || strings.TrimSpace(string(data[8:16])) != "BR23" || strings.TrimSpace(string(data[16:32])) != "UBOOT1.00" {
			return errors.New("unexpected SI SCSI INQUIRY")
		}

		if e = check(); e != nil {
			return fmt.Errorf("BR23 attachment check failed: %v", e)
		}

		if e = readyCtx.Err(); e != nil {
			return e
		}

		h = local
		keep = true

		return nil
	}, siWindowsTransientStorage, check)
	if err != nil {
		return err
	}

	defer windows.CloseHandle(h)

	fmt.Printf("Verified BR23 UBOOT1.00 at %s (Windows).\n", location)

	return action(h, check)
}

// Win32 errors 31 (ERROR_GEN_FAILURE) and 21 (ERROR_NOT_READY) only.
// USB disconnect, denied access, malformed replies, attachment mismatches,
// all other failures fail closed. No general retry wrapper around transfers.
func siWindowsTransientStorage(err error) bool {
	return errors.Is(err, windows.ERROR_GEN_FAILURE) || errors.Is(err, windows.ERROR_NOT_READY)
}
func siRetryablePrewriteRead(err error) bool { return siWindowsTransientStorage(err) }

func withSIOpenDevice(ctx context.Context, location string, action func(siExchange, func(bool), func() error) error) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return withSIOpenDeviceLocked(ctx, location, action)
}

func withSIOpenDeviceLocked(ctx context.Context, location string, action func(siExchange, func(bool), func() error) error) error {
	return withSIWindowsDiskLocked(ctx, location, func(h windows.Handle, check func() error) error {
		enabled := false
		xfer := func(ctx context.Context, out bool, cdb [16]byte, data []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}

			if err := check(); err != nil {
				return err
			}

			if err := validateSIOpenCommand(out, cdb, data, enabled); err != nil {
				return err
			}

			if err := siWindowsTransfer(h, out, cdb[:], data, true); err != nil {
				return err
			}

			return check()
		}

		return action(xfer, func(v bool) { enabled = v }, check)
	})
}
func probeSILoader(ctx context.Context, location string) error {
	return withSIWindowsDisk(ctx, location, func(windows.Handle, func() error) error { return nil })
}
func probeSIRAM(ctx context.Context, location string) error {
	return withSIOpenDevice(ctx, location, func(xfer siExchange, _ func(bool), _ func() error) error {
		if err := verifySIRAM(ctx, xfer); err != nil {
			return err
		}

		fmt.Println("Verified volatile BR23 RAM read/write/readback and restoration.")

		return nil
	})
}
func resetSIOpenLoader(ctx context.Context, location string) error {
	release, err := usb.Lock()
	if err != nil {
		return err
	}
	defer release()

	return resetSIOpenLoaderLocked(ctx, location)
}

func resetSIOpenLoaderLocked(ctx context.Context, location string) error {
	return withSIWindowsDiskLocked(ctx, location, func(h windows.Handle, check func() error) error {
		r := make([]byte, 16)

		c := siOpenCDB(0xfc0a, 0, 0, nil)
		if err := siWindowsTransfer(h, false, c[:], r, true); err != nil {
			return err
		}

		if err := validateSIOpenNORIdentity(r); err != nil {
			return fmt.Errorf("%w; unverified running SI RAM loader; no reset sent", err)
		}

		if err := check(); err != nil {
			return err
		}

		c = siOpenCDB(0xfc14, 0, 0, nil)
		if err := siWindowsTransfer(h, false, c[:], r, true); err != nil {
			return err
		}

		if !bytes.Equal(r[:2], []byte{0xfc, 0x14}) {
			return errors.New("unexpected SI loader buffer response")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		c = siOpenCDB(0xfc0c, 1, 0, nil)

		fmt.Println("Requesting public BR23 loader restart. Verify controller identity after USB re-enumeration.")

		return siWindowsTransfer(h, false, c[:], r, true)
	})
}
