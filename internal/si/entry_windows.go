package si

import (
	"context"
	"errors"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
)

func enterBR23(ctx context.Context, s *device.Session) error {
	return enterBR23With(ctx, s, requestEntry)
}

func enterBR23With(ctx context.Context, s *device.Session, request func(context.Context, *device.Session) error) error {
	return withAdmin(processElevated, func() error {
		location := s.Location
		if err := request(ctx, s); err != nil {
			return err
		}

		s.Close()

		wait, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()

		for {
			if _, err := findDisk(location); err == nil {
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
