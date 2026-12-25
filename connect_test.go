package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/telesma-app/hid"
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
		kind target
	}{{wired, rf}, {receiver, dongle}} {
		a, err := pair("USB(1)", []hid.DeviceInfo{tc.h, cfg})
		if err != nil || a.kind != tc.kind || a.otaPath != tc.h.Path || a.configPath != "a" || a.location != "USB(1)" {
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

// The remaining tests call the real system APIs but never open a device.
func TestProcesses(t *testing.T) {
	names, err := processes()
	if err != nil {
		t.Fatal(err)
	}
	// Linux and macOS truncate long names to 15 or 16 bytes.
	self := filepath.Base(os.Args[0])
	if !slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.HasPrefix(self, n) }) {
		t.Fatalf("%s not found in %q", self, names)
	}
}

func TestLock(t *testing.T) {
	release, err := lockDevice()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := lockDevice(); err == nil {
		t.Fatal("second session accepted")
	}

	release()

	release, err = lockDevice()
	if err != nil {
		t.Fatal(err)
	}

	release()
}
