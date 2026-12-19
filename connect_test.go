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

func TestPair(t *testing.T) {
	d := usbDevice{id: "F5", location: "USB(1)"}
	cfg := hid.DeviceInfo{UsagePage: 0xffa0, Usage: 1, ParentDeviceID: "F5", Path: "a"}
	wired := hid.DeviceInfo{UsagePage: 0xffef, ParentDeviceID: "F5", Path: "b"}
	receiver := hid.DeviceInfo{UsagePage: 0xffee, ParentDeviceID: "F5", Path: "c"}
	other := wired

	other.ParentDeviceID = "G2"
	for _, bad := range [][]hid.DeviceInfo{{cfg}, {wired}, {cfg, cfg, receiver}, {cfg, wired, receiver}, {cfg, other}} {
		if _, err := pair(d, bad); err == nil {
			t.Fatal("accepted ambiguous or mixed USB interfaces")
		}
	}

	for _, tc := range []struct {
		h    hid.DeviceInfo
		kind target
	}{{wired, rf}, {receiver, dongle}} {
		a, err := pair(d, []hid.DeviceInfo{tc.h, cfg})
		if err != nil || a.kind != tc.kind || a.otaPath != tc.h.Path || a.configPath != "a" {
			t.Fatalf("pair: %+v, %v", a, err)
		}
	}
}

func TestSingleDevice(t *testing.T) {
	parentOf := func(h hid.DeviceInfo) (string, error) {
		if h.Path == "error" {
			return "", errors.New("unplugged")
		}

		return strings.TrimRight(h.Path, "0123456789"), nil
	}
	for _, bad := range [][]hid.DeviceInfo{nil, {{Path: ""}}, {{Path: "a1"}, {Path: "b1"}}, {{Path: "a1"}, {Path: "error"}}} {
		if _, err := singleDevice(bad, parentOf); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	infos := []hid.DeviceInfo{{Path: "a1"}, {Path: "a2"}}

	d, err := singleDevice(infos, parentOf)
	if err != nil || d.id != "a" || d.location != "a" || infos[0].ParentDeviceID != "a" || infos[1].ParentDeviceID != "a" {
		t.Fatalf("%+v, %+v, %v", d, infos, err)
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
