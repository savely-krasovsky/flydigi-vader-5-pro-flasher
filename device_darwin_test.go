package main

import (
	"strconv"
	"testing"

	"github.com/telesma-app/hid"
)

func TestLocationID(t *testing.T) {
	// Also checks that every IOKit symbol resolves without any HID device.
	if _, err := locationID(1); err == nil {
		t.Fatal("found an unknown registry entry")
	}

	for h, err := range hid.Enumerate() {
		if err != nil || h == nil {
			continue
		}

		id, err := strconv.ParseUint(h.Path, 16, 64)
		if err != nil {
			t.Fatalf("path is not a registry entry ID: %v", err)
		}

		location, err := locationID(id)
		t.Logf("usage page %04x: location %08x, %v", h.UsagePage, location, err)
	}
}
