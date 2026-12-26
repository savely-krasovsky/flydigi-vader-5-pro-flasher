package main

import (
	"context"
	"errors"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

func enterSIPlatform(ctx context.Context, s *device.Session) error {
	return enterSIPlatformWith(ctx, s, requestSIEntry)
}

func enterSIPlatformWith(ctx context.Context, s *device.Session, request func(context.Context, *device.Session) error) error {
	return withWindowsSIEntryPrivilege(siWindowsProcessElevated, func() error {
		location := s.Location
		if err := request(ctx, s); err != nil {
			return err
		}

		s.Close()

		wait, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()

		for {
			if _, err := findSIWindowsDisk(location); err == nil {
				return nil
			}

			select {
			case <-wait.Done():
				return errors.New("BR23 disk interface did not appear at the original USB location")
			case <-time.After(250 * time.Millisecond):
			}
		}
	})
}
