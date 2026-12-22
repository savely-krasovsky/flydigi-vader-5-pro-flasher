package main

import (
	"context"
	"errors"
	"os"
)

func dumpSIOpen(ctx context.Context, location, loaderPath, output string) error {
	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(blob); err != nil {
		return err
	}

	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("output already exists or could not be checked")
	}

	return withSIOpenDevice(ctx, location, func(xfer siReadOnlyExchange, enable func(bool), check func() error) error {
		data, err := readSIPhysicalFlash(ctx, blob, xfer)
		if err != nil {
			return err
		}

		return saveSIRead(output, data)
	})
}
