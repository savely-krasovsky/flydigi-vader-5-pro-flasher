package usb

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"github.com/telesma-app/hid"
	"golang.org/x/sys/windows"
)

// DEVPKEY_Device_Parent.
var ParentKey = windows.DEVPROPKEY{
	FmtID: windows.DEVPROPGUID(windows.GUID{Data1: 0x4340a6c5, Data2: 0x93fa, Data3: 0x4706, Data4: [8]byte{0x97, 0x2c, 0x7b, 0x64, 0x80, 0x08, 0xa5, 0xa7}}),
	PID:   8,
}

// The HID interfaces already carry the IDs of their USB device.
func CheckIdentity(string) error { return nil }

// Each visits every present USB device with its ID in upper case.
func Each(visit func(windows.DevInfo, *windows.DevInfoData, string) error) error {
	set, err := windows.SetupDiGetClassDevsEx(nil, "USB", 0, windows.DIGCF_PRESENT|windows.DIGCF_ALLCLASSES, 0, "")
	if err != nil {
		return err
	}
	defer set.Close()

	for i := 0; ; i++ {
		info, err := set.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return nil
		}

		if err != nil {
			return err
		}

		id, err := set.DeviceInstanceID(info)
		if err != nil {
			return err
		}

		if err := visit(set, info, strings.ToUpper(id)); err != nil {
			return err
		}
	}
}

// LocationPath names the USB port of a device.
func LocationPath(set windows.DevInfo, info *windows.DevInfoData) (string, error) {
	v, err := set.DeviceRegistryProperty(info, windows.SPDRP_LOCATION_PATHS)
	if err != nil {
		return "", fmt.Errorf("USB location: %w", err)
	}

	paths, ok := v.([]string)
	if !ok || len(paths) == 0 || paths[0] == "" {
		return "", errors.New("missing USB location")
	}

	return paths[0], nil
}

// OpenHID opens a HID interface.
func OpenHID(path string, timeout time.Duration) (*hid.Device, error) {
	return hid.OpenPath(path, hid.WithReadTimeout(timeout))
}

// Lock excludes other sessions of this program until it is released.
func Lock() (func(), error) {
	name, err := windows.UTF16PtrFromString("Local\\flydigi-vader-5-pro-flasher")
	if err != nil {
		return nil, err
	}

	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return nil, errors.New("another flydigi-vader-5-pro-flasher session is running")
	}

	if err != nil {
		return nil, err
	}

	return func() { windows.CloseHandle(h) }, nil
}

// Processes lists the names of the running programs.
func Processes() ([]string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var (
		names []string
		p     windows.ProcessEntry32
	)

	p.Size = uint32(unsafe.Sizeof(p))
	for err = windows.Process32First(snap, &p); err == nil; err = windows.Process32Next(snap, &p) {
		names = append(names, windows.UTF16ToString(p.ExeFile[:]))
	}

	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return names, nil
	}

	return nil, err
}
