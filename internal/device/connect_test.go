package device

import (
	"errors"
	"testing"

	"github.com/telesma-app/hid"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func at(location, path string, usagePage, usage uint16) hid.DeviceInfo {
	h := hid.DeviceInfo{UsagePage: usagePage, Usage: usage, Path: path}
	if location != "" {
		h.USBLocation.Value = &location
	}

	return h
}

func TestPair(t *testing.T) {
	cfg := at("USB(1)", "a", 0xffa0, 1)
	wired := at("USB(1)", "b", 0xffef, 0)
	receiver := at("USB(1)", "c", 0xffee, 0)
	other := at("USB(2)", "b", 0xffef, 0)
	unknown := at("", "b", 0xffef, 0)

	for _, bad := range [][]hid.DeviceInfo{{cfg}, {wired}, {cfg, cfg, receiver}, {cfg, wired, receiver}, {cfg, other}, {cfg, unknown}} {
		if _, err := pair("USB(1)", bad); err == nil {
			t.Fatal("accepted ambiguous or mixed USB interfaces")
		}
	}

	for _, tc := range []struct {
		h    hid.DeviceInfo
		kind firmware.Target
	}{{wired, firmware.RF}, {receiver, firmware.Dongle}} {
		a, err := pair("USB(1)", []hid.DeviceInfo{tc.h, cfg})
		if err != nil || a.Kind != tc.kind || a.OTAPath != tc.h.Path || a.configPath != "a" || a.Location != "USB(1)" {
			t.Fatalf("pair: %+v, %v", a, err)
		}
	}
}

func TestSingleDevice(t *testing.T) {
	failed := at("", "a2", 0xffef, 0)
	failed.USBLocation.Err = errors.New("unplugged")

	for _, bad := range [][]hid.DeviceInfo{
		nil,
		{at("", "a1", 0xffa0, 1)},
		{at("a", "a1", 0xffa0, 1), at("b", "b1", 0xffef, 0)},
		{at("a", "a1", 0xffa0, 1), failed},
	} {
		if _, err := singleDevice(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	location, err := singleDevice([]hid.DeviceInfo{at("a", "a1", 0xffa0, 1), at("a", "a2", 0xffef, 0)})
	if err != nil || location != "a" {
		t.Fatalf("%q, %v", location, err)
	}
}

func TestConflicts(t *testing.T) {
	for name, want := range map[string]bool{"Steam.exe": true, "steam": true, "steam_osx": true, "padctl": true, "steamwebhelper": false, "": false} {
		if conflicts(name) != want {
			t.Errorf("%q: want %t", name, want)
		}
	}
}
