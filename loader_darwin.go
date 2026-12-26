package main

import (
	"errors"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

// The loader interface has no interrupt endpoint. It is unknown whether macOS
// exposes such a HID device, so do not leave normal mode to find out.
func prepareLoader(device.Attachment) (loaderWaiter, error) {
	return nil, errors.New("updating the Main processor is not supported on macOS")
}
