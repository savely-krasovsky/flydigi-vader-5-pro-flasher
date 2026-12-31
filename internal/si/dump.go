package si

import (
	"context"
	"errors"
	"os"
)

// Dump saves the full flash of a chip that is already in BR23 mode.
func Dump(ctx context.Context, location, loaderPath, output string) error {
	blob, err := os.ReadFile(loaderPath)
	if err != nil {
		return err
	}

	if err := verifyOpenLoader(blob); err != nil {
		return err
	}

	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("the output file already exists or cannot be checked")
	}

	return withDevice(ctx, location, func(xfer exchange, enable func(bool), check func() error) error {
		data, err := readPhysicalFlash(ctx, blob, xfer)
		if err != nil {
			return err
		}

		return saveFlash(output, data)
	})
}
