//go:build linux || windows

package main

import (
	"context"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

func requestSIEntry(ctx context.Context, s *device.Session) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	return device.Write(ctx, s.Config, siSwitchFrame())
}
