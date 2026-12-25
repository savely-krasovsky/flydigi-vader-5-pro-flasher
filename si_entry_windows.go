package main

import (
	"context"
	"errors"
	"time"
)

func enterSIPlatform(ctx context.Context, s *session) error {
	return enterSIPlatformWith(ctx, s, requestSIEntry)
}

func enterSIPlatformWith(ctx context.Context, s *session, request func(context.Context, *session) error) error {
	return withWindowsSIEntryPrivilege(siWindowsProcessElevated, func() error {
		location := s.location
		if err := request(ctx, s); err != nil {
			return err
		}

		s.close()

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
