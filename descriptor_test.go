package main

import (
	"bytes"
	"testing"

	"github.com/telesma-app/hid"
)

func TestDescriptorUsage(t *testing.T) {
	// The report descriptors of the four 37D7:2401 interfaces. The two OTA
	// descriptors start with Usage 0 and later repeat Usage 1, 2 or 3.
	for _, tc := range []struct {
		name        string
		descriptor  []byte
		page, usage uint16
	}{
		{
			"configuration",
			append([]byte{0x06, 0xa0, 0xff, 0x09, 0x01, 0xa1, 0x01}, f5Config[7:]...),
			0xffa0, 1,
		},
		{
			"wired OTA",
			append([]byte{0x06, 0xef, 0xff, 0x09, 0x00, 0xa1, 0x01, 0x85, 0x05}, otaDescriptor(rf)[9:]...),
			0xffef, 0,
		},
		{
			"receiver OTA",
			append([]byte{0x06, 0xee, 0xff, 0x09, 0x00, 0xa1, 0x01, 0x85, 0x05}, otaDescriptor(dongle)[9:]...),
			0xffee, 0,
		},
		{
			"standard HID",
			[]byte{0x05, 0x01, 0x09, 0x02, 0xa1, 0x01, 0x09, 0x01, 0xa1, 0x00, 0xc0, 0xc0},
			0x0001, 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, usage, err := descriptorUsage(tc.descriptor)
			if err != nil || page != tc.page || usage != tc.usage {
				t.Fatalf("got page %#04x usage %#04x: %v", page, usage, err)
			}
		})
	}

	// Long items are skipped instead of being parsed as short items.
	long := []byte{0xfe, 0x02, 0x00, 0xaa, 0xbb, 0x05, 0x01, 0x09, 0x02}
	if page, usage, err := descriptorUsage(long); err != nil || page != 1 || usage != 2 {
		t.Fatalf("long item: page %#x usage %#x: %v", page, usage, err)
	}

	for _, bad := range [][]byte{
		nil,
		{0x05, 0x01},
		{0x09, 0x02},
		{0x05, 0x01, 0x09},
		{0xfe, 0x04, 0x00, 0xaa},
		{0x06, 0x01, 0xff, 0x09},
	} {
		if _, _, err := descriptorUsage(bad); err == nil {
			t.Errorf("accepted malformed descriptor %x", bad)
		}
	}
}

func TestPairWithDescriptorUsages(t *testing.T) {
	d := usbDevice{id: "F5", location: "USB(1)"}

	cfgDesc := append([]byte{0x06, 0xa0, 0xff, 0x09, 0x01, 0xa1, 0x01}, f5Config[7:]...)
	otaDesc := append([]byte{0x06, 0xef, 0xff, 0x09, 0x00, 0xa1, 0x01, 0x85, 0x05}, otaDescriptor(rf)[9:]...)

	for _, tc := range []struct {
		name string
		desc []byte
		kind target
	}{
		{"wired", otaDesc, rf},
		{"receiver", bytes.Replace(otaDesc, []byte{0x06, 0xef, 0xff}, []byte{0x06, 0xee, 0xff}, 1), dongle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cp, cu, err := descriptorUsage(cfgDesc)
			if err != nil {
				t.Fatal(err)
			}

			op, ou, err := descriptorUsage(tc.desc)
			if err != nil {
				t.Fatal(err)
			}

			a, err := pair(d, []hid.DeviceInfo{
				{UsagePage: op, Usage: ou, Path: "ota", ParentDeviceID: d.id},
				{UsagePage: cp, Usage: cu, Path: "cfg", ParentDeviceID: d.id},
			})
			if err != nil || a.kind != tc.kind || a.otaPath != "ota" || a.configPath != "cfg" {
				t.Fatalf("pair: %+v, %v", a, err)
			}
		})
	}
}
