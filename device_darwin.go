package main

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/telesma-app/hid"
	"golang.org/x/sys/unix"
)

const permissionHint = "allow the terminal in Privacy & Security > Input Monitoring, or run with sudo"

// IOKit HID metadata already reports zero usages correctly.
func enrichHIDInfo(*hid.DeviceInfo) error { return nil }

func findDevice() (usbDevice, []hid.DeviceInfo, error) {
	infos, err := enumerate()
	if err != nil {
		return usbDevice{}, nil, err
	}

	d, err := singleDevice(infos, func(h hid.DeviceInfo) (string, error) {
		// The library uses the I/O Registry entry ID as the path.
		id, err := strconv.ParseUint(h.Path, 16, 64)
		if err != nil {
			return "", err
		}

		location, err := locationID(id)
		if err != nil {
			return "", err
		}

		return fmt.Sprintf("USB location 0x%08x", location), nil
	})

	return d, infos, err
}

// The HID library does not expose LocationID, which encodes the USB port path.
type ioKit struct {
	entryIDMatching func(uint64) uintptr
	matchingService func(uint32, uintptr) uint32
	searchProperty  func(uint32, string, uintptr, uintptr, uint32) uintptr
	objectRelease   func(uint32) int32
	createString    func(uintptr, string, uint32) uintptr
	typeID          func(uintptr) uintptr
	numberTypeID    func() uintptr
	numberValue     func(uintptr, int, unsafe.Pointer) bool
	release         func(uintptr)
}

var loadIOKit = sync.OnceValues(func() (*ioKit, error) {
	const frameworks = "/System/Library/Frameworks/"

	cf, err := purego.Dlopen(frameworks+"CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}

	io, err := purego.Dlopen(frameworks+"IOKit.framework/IOKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}

	k := new(ioKit)
	purego.RegisterLibFunc(&k.entryIDMatching, io, "IORegistryEntryIDMatching")
	purego.RegisterLibFunc(&k.matchingService, io, "IOServiceGetMatchingService")
	purego.RegisterLibFunc(&k.searchProperty, io, "IORegistryEntrySearchCFProperty")
	purego.RegisterLibFunc(&k.objectRelease, io, "IOObjectRelease")
	purego.RegisterLibFunc(&k.createString, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&k.typeID, cf, "CFGetTypeID")
	purego.RegisterLibFunc(&k.numberTypeID, cf, "CFNumberGetTypeID")
	purego.RegisterLibFunc(&k.numberValue, cf, "CFNumberGetValue")
	purego.RegisterLibFunc(&k.release, cf, "CFRelease")

	return k, nil
})

func locationID(entry uint64) (uint32, error) {
	const (
		utf8           = 0x08000100
		numberSInt64   = 4
		searchUpstream = 1 | 2 // kIORegistryIterateRecursively | kIORegistryIterateParents
	)

	k, err := loadIOKit()
	if err != nil {
		return 0, err
	}

	matching := k.entryIDMatching(entry)
	if matching == 0 {
		return 0, errors.New("IORegistryEntryIDMatching failed")
	}

	service := k.matchingService(0, matching) // consumes the dictionary
	if service == 0 {
		return 0, errors.New("HID interface disappeared")
	}
	defer k.objectRelease(service)

	key := k.createString(0, "LocationID", utf8)
	if key == 0 {
		return 0, errors.New("CFStringCreateWithCString failed")
	}
	defer k.release(key)

	value := k.searchProperty(service, "IOService", key, 0, searchUpstream)
	if value == 0 {
		return 0, errors.New("HID interface has no LocationID")
	}
	defer k.release(value)

	var n int64
	if k.typeID(value) != k.numberTypeID() || !k.numberValue(value, numberSInt64, unsafe.Pointer(&n)) || uint32(n) == 0 {
		return 0, errors.New("invalid LocationID")
	}

	return uint32(n), nil
}

func processes() ([]string, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}

	names := make([]string, len(procs))
	for i := range procs {
		names[i] = unix.ByteSliceToString(procs[i].Proc.P_comm[:])
	}

	return names, nil
}
