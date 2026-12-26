//go:build !linux && !windows

package main

import (
	"context"
	"errors"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

func probeSILoader(_ context.Context, _ string) error {
	return errors.New("native SI loader inspection is currently supported only on Linux")
}

func probeSIRAM(_ context.Context, _ string) error {
	return errors.New("native SI RAM inspection is currently supported only on Linux")
}

func withSIOpenDevice(_ context.Context, _ string, _ func(siExchange, func(bool), func() error) error) error {
	return errors.New("native SI access currently supports Linux and experimental Windows")
}

func resetSIOpenLoader(_ context.Context, _ string) error {
	return errors.New("native SI loader reset is currently supported only on Linux")
}

func withSIOpenDeviceLocked(ctx context.Context, location string, action func(siExchange, func(bool), func() error) error) error {
	return withSIOpenDevice(ctx, location, action)
}

func resetSIOpenLoaderLocked(ctx context.Context, location string) error {
	return resetSIOpenLoader(ctx, location)
}

func enterSIPlatform(_ context.Context, _ *device.Session) error {
	return errors.New("native SI mode entry not supported on this OS")
}

func enterSIPlatformWith(_ context.Context, _ *device.Session, _ func(context.Context, *device.Session) error) error {
	return errors.New("native SI mode entry not supported on this OS")
}
