package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"github.com/telesma-app/hid"
	"golang.org/x/sys/windows"
)

const usbID = "USB\\VID_37D7&PID_2401"

// A HID collection's immediate parent is the composite interface (MI_nn).
// Resolve one more level to validate both collections against one USB port.
var parentKey = windows.DEVPROPKEY{
	FmtID: windows.DEVPROPGUID(windows.GUID{Data1: 0x4340a6c5, Data2: 0x93fa, Data3: 0x4706, Data4: [8]byte{0x97, 0x2c, 0x7b, 0x64, 0x80, 0x08, 0xa5, 0xa7}}),
	PID:   8,
}

func findDevice() (usbDevice, []hid.DeviceInfo, error) {
	d, parents, err := findUSB()
	if err != nil {
		return d, nil, err
	}

	infos, err := enumerate()
	for i := range infos {
		infos[i].ParentDeviceID = parents[strings.ToUpper(infos[i].ParentDeviceID)]
	}

	return d, infos, err
}

// eachUSB visits every present USB device with its ID in upper case.
func eachUSB(visit func(windows.DevInfo, *windows.DevInfoData, string) error) error {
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

// locationPath names the USB port of a device.
func locationPath(set windows.DevInfo, info *windows.DevInfoData) (string, error) {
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

// findUSB also maps each composite interface to its USB device.
func findUSB() (d usbDevice, parents map[string]string, err error) {
	parents = make(map[string]string)

	err = eachUSB(func(set windows.DevInfo, info *windows.DevInfoData, id string) error {
		switch {
		case strings.HasPrefix(id, usbID+"\\"):
			if d.id != "" {
				return errors.New("multiple F5 USB devices, connect only one cable or receiver")
			}

			d.id = id

			var err error

			d.location, err = locationPath(set, info)

			return err
		case strings.HasPrefix(id, usbID+"&MI_"):
			v, err := windows.SetupDiGetDeviceProperty(set, info, &parentKey)
			if err != nil {
				return fmt.Errorf("USB interface parent: %w", err)
			}

			parent, _ := v.(string)
			parents[id] = strings.ToUpper(parent)
		}

		return nil
	})
	if err != nil {
		return d, nil, err
	}

	if d.id == "" {
		return d, nil, errors.New("no 37D7:2401 USB device found")
	}

	return d, parents, nil
}

// HID metadata from the Windows HID APIs already reports zero usages correctly.
func enrichHIDInfo(*hid.DeviceInfo) error { return nil }

func openHID(path string, timeout time.Duration) (hidPort, error) {
	return hid.OpenPath(path, hid.WithReadTimeout(timeout))
}

func lockDevice() (func(), error) {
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

func processes() ([]string, error) {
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
