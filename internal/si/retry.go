package si

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Readiness errors may be retried only before the action callback is invoked.
// Each attempt must reopen the exact originally bound interface and close it
// on failure. The action itself is never retried, including reset, RAM upload,
// or flash erase/program. This helper also makes the policy host-testable.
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

	for n := 0; n < attempts; n++ {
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

		if n+1 == attempts {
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

// A fresh read transaction may be attempted once after a narrowly classified
// pre-write transient read error, only on the same live verified loader.
// Discard all partial data; no RAM upload or mutation retry. Only called for
// read verification while the write gate is disabled, never while executing
// mutations.
func readOnlyRetry(ctx context.Context, read func() ([]byte, error), retryable func(error) bool, verify func() error) ([]byte, error) {
	b, firstErr := read()
	if firstErr == nil || !retryable(firstErr) {
		return b, firstErr
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := verify(); err != nil {
		return nil, fmt.Errorf("SI read failed (%v), same running loader could not be reverified: %w", firstErr, err)
	}

	fmt.Fprintln(messages, "Transient read-only SI storage error; retrying one complete read transaction on the same verified loader (no writes).")

	b, err := read()
	if err != nil {
		return nil, fmt.Errorf("SI full read-only transaction retry failed (first error: %v); no mutation retried, automatic reset not attempted: %w", firstErr, err)
	}

	return b, nil
}
