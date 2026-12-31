package si

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// waitReady repeats attempt while it fails with a retryable error, at most
// attempts times with a pause in between. check runs before every attempt and
// after a failed one. It is for opening the device: the action that follows
// is never repeated.
func waitReady(
	ctx context.Context,
	attempts int,
	pause time.Duration,
	attempt func() error,
	retryable func(error) bool,
	check func() error,
) error {
	if attempts < 1 || attempt == nil || retryable == nil || check == nil {
		return errors.New("invalid SI readiness policy")
	}

	for tries := 0; tries < attempts; tries++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := check(); err != nil {
			return err
		}

		err := attempt()
		if err == nil {
			return nil
		}

		if !retryable(err) {
			return err
		}

		if tries+1 == attempts {
			return fmt.Errorf("the BR23 disk was not ready after %d attempts: %w", attempts, err)
		}

		if err := check(); err != nil {
			return fmt.Errorf("the SI chip was reconnected while waiting for the BR23 disk: %w", err)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}

	return errors.New("SI readiness exhausted")
}

// readOnlyRetry repeats a failed read once if its error is retryable and
// verify still accepts the running loader. The data of the failed read is
// dropped. It is used only while flash writes are disabled.
func readOnlyRetry(
	ctx context.Context,
	read func() ([]byte, error),
	retryable func(error) bool,
	verify func() error,
) ([]byte, error) {
	data, firstErr := read()
	if firstErr == nil || !retryable(firstErr) {
		return data, firstErr
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := verify(); err != nil {
		return nil, fmt.Errorf("the SI read failed (%v) and the loader could not be checked again: %w", firstErr, err)
	}

	fmt.Fprintln(messages, "The SI read failed with a transient error. Reading once more from the start.")

	data, err := read()
	if err != nil {
		return nil, fmt.Errorf("the repeated SI read failed too (first error: %v): %w", firstErr, err)
	}

	return data, nil
}
