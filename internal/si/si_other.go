//go:build !linux && !windows

package si

import (
	"context"
	"errors"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

// ProbeLoader checks that a BR23 loader answers.
func ProbeLoader(_ context.Context, _ string) error {
	return errors.New("native SI loader inspection is supported only on Linux and Windows")
}

// ProbeRAM writes, reads and restores one block of RAM.
func ProbeRAM(_ context.Context, _ string) error {
	return errors.New("native SI RAM inspection is supported only on Linux and Windows")
}

func withDevice(_ context.Context, _ string, _ deviceAction) error {
	return errors.New("native SI access currently supports Linux and experimental Windows")
}

// ResetLoader restarts the firmware from a running loader.
func ResetLoader(_ context.Context, _ string) error {
	return errors.New("native SI loader reset is supported only on Linux and Windows")
}

func withDeviceLocked(ctx context.Context, location string, action deviceAction) error {
	return withDevice(ctx, location, action)
}

func resetLoaderLocked(ctx context.Context, location string) error {
	return ResetLoader(ctx, location)
}

func enterBR23(_ context.Context, _ *device.Session) error {
	return errors.New("native SI mode entry not supported on this OS")
}

func enterBR23With(_ context.Context, _ *device.Session, _ func(context.Context, *device.Session) error) error {
	return errors.New("native SI mode entry not supported on this OS")
}
