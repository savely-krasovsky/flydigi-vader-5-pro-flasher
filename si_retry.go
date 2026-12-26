package main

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
func siWaitReady(ctx context.Context, attempts int, pause time.Duration, attempt func() error, retryable func(error) bool, check func() error) error {
	if attempts < 1 || attempt == nil || retryable == nil || check == nil {
		return errors.New("invalid SI readiness policy")
	}

	for n := 0; n < attempts; n++ {
		if e := ctx.Err(); e != nil {
			return e
		}

		if e := check(); e != nil {
			return e
		}

		e := attempt()
		if e == nil {
			return nil
		}

		if !retryable(e) {
			return e
		}

		if n+1 == attempts {
			return fmt.Errorf("BR23 storage readiness exhausted (%d attempts): %w", attempts, e)
		}

		if e2 := check(); e2 != nil {
			return fmt.Errorf("BR23 attachment changed during readiness wait: %w", e2)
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
// Discard all partial data; no RAM upload or mutation retry. Only called for read verification while the write gate is disabled, never while executing mutations.
func siReadOnlyRetry(ctx context.Context, read func() ([]byte, error), retryable func(error) bool, verify func() error) ([]byte, error) {
	b, e := read()
	if e == nil || !retryable(e) {
		return b, e
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := verify(); err != nil {
		return nil, fmt.Errorf("SI read failed (%v), same running loader could not be reverified: %w", e, err)
	}

	fmt.Println("Transient read-only SI storage error; retrying one complete read transaction on the same verified loader (no writes).")

	firstError := e

	b, e = read()
	if e != nil {
		return nil, fmt.Errorf("SI full read-only transaction retry failed (first error: %v); no mutation retried, automatic reset not attempted: %w", firstError, e)
	}

	return b, nil
}
