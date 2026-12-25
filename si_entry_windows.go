package main

import (
	"context"
	"errors"
	"time"
)

func enterSIPlatform(ctx context.Context, s *session) error {
	location := s.location
	if err := requestSIEntry(ctx, s); err != nil {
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
}
