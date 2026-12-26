//go:build linux || windows

package mainloader

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	loaderVendorID  = 0x0483
	loaderProductID = 0x5720
)

var errLoaderAbsent = errors.New("no loader on the original USB port")

// pollLoader retries find until it returns a device, fails or the time is up.
func pollLoader(ctx context.Context, limit time.Duration, find func() (Loader, error)) (Loader, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	for {
		l, err := find()
		if err == nil {
			return l, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w (%w)", err, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}
