//go:build linux || windows

package main

import (
	"context"
	"runtime"
	"time"
)

func requestSIEntry(ctx context.Context, s *session) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	return write(ctx, s.config, siSwitchFrame(runtime.GOOS == "windows"))
}
