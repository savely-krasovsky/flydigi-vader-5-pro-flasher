package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/telesma-app/hid"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

type hidWaiter struct{ location string }

func prepareLoader(a device.Attachment) (loaderWaiter, error) {
	return hidWaiter{a.Location}, nil
}

func (hidWaiter) Close() error { return nil }

func (w hidWaiter) Wait(ctx context.Context) (loader, error) {
	// The first connection includes the driver installation.
	return pollLoader(ctx, 30*time.Second, w.find)
}

func (w hidWaiter) find() (loader, error) {
	// Other products share this VID and PID, so take only the one at the port.
	// Its location may be missing while the device is being set up.
	for h, err := range hid.Enumerate(hid.WithVendorID(loaderVendorID), hid.WithProductID(loaderProductID), hid.WithUSBLocation(w.location)) {
		if h == nil {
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
