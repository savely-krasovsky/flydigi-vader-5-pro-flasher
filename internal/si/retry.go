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
			return fmt.Errorf("BR23 storage readiness exhausted (%d attempts): %w", attempts, err)
		}

		if err := check(); err != nil {
			return fmt.Errorf("BR23 attachment changed during readiness wait: %w", err)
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
		return nil, fmt.Errorf("SI read failed (%v), same running loader could not be reverified: %w", firstErr, err)
	}

	fmt.Fprintln(messages, "Transient read-only SI storage error; retrying one complete read transaction on the same verified loader (no writes).")

	data, err := read()
	if err != nil {
		return nil, fmt.Errorf("SI full read-only transaction retry failed (first error: %v); no mutation retried, automatic reset not attempted: %w", firstErr, err)
	}

	return data, nil
}
