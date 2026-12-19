package main

import "errors"

// The loader interface has no interrupt endpoint. It is unknown whether macOS
// exposes such a HID device, so do not leave normal mode to find out.
func prepareLoader(attachment) (loaderWaiter, error) {
	return nil, errors.New("updating the Main processor is not supported on macOS")
}
