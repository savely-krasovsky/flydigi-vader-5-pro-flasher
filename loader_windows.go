package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/telesma-app/hid"
	"golang.org/x/sys/windows"
)

const loaderUSBID = "USB\\VID_0483&PID_5720"

type hidWaiter struct{ location string }

func prepareLoader(a attachment) (loaderWaiter, error) {
	return hidWaiter{a.location}, nil
}

func (hidWaiter) Close() error { return nil }

func (w hidWaiter) wait(ctx context.Context) (loader, error) {
	// The first connection includes the driver installation.
	return pollLoader(ctx, 30*time.Second, w.find)
}

// loaderInstance returns the USB device ID of the loader at a port. Other
// products share this VID and PID, so ignore them.
func loaderInstance(location string) (string, error) {
	var instance string

	err := eachUSB(func(set windows.DevInfo, info *windows.DevInfoData, id string) error {
		if !strings.HasPrefix(id, loaderUSBID+"\\") {
			return nil
		}

		// The property may be missing while the device is being set up.
		if found, err := locationPath(set, info); err == nil && found == location {
			instance = id
		}

		return nil
	})
	if err == nil && instance == "" {
		err = errLoaderAbsent
	}

	return instance, err
}

func (w hidWaiter) find() (loader, error) {
	instance, err := loaderInstance(w.location)
	if err != nil {
		return nil, err
	}

	for h, err := range hid.Enumerate(hid.WithVendorID(loaderVendorID), hid.WithProductID(loaderProductID)) {
		if h == nil || !strings.EqualFold(h.ParentDeviceID, instance) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("loader metadata: %w", err)
		}

		if !isLoader(h) {
			return nil, errors.New("unexpected USB device instead of the Main loader")
		}

		d, err := hid.OpenPath(h.Path)
		if err != nil {
			return nil, fmt.Errorf("open loader: %w", err)
		}

		return d, nil
	}

	return nil, errLoaderAbsent
}

// Windows does not expose raw descriptors here. Check the names and usage.
func isLoader(h *hid.DeviceInfo) bool {
	return h.MfrStr.Value != nil && *h.MfrStr.Value == "MEGAHUNT" &&
		h.ProductStr.Value != nil && *h.ProductStr.Value == "MH Offline Downloader" &&
		h.UsagePage == 0x00ff && h.Usage == 1
}
