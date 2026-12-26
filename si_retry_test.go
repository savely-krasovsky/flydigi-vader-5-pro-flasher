package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSIReadinessPolicy(t *testing.T) {
	transient := errors.New("Win32 error31")
	other := errors.New("wrong INQUIRY")
	disconnect := errors.New("USB detached")

	for _, tc := range []struct {
		name                     string
		fails                    int
		nonretry, detach, cancel bool
		calls                    int
		ok                       bool
	}{
		{"two transient failures", 2, false, false, false, 3, true}, {"exhausted repeated 31", 4, false, false, false, 4, false}, {"mismatch", 1, true, false, false, 1, false}, {"disconnect after first", 1, false, true, false, 1, false}, {"context timeout", 1, false, false, true, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			calls := 0

			err := siWaitReady(ctx, 4, time.Millisecond, func() error {
				calls++

				if tc.cancel {
					cancel()
				}

				if calls <= tc.fails {
					if tc.nonretry {
						return other
					}

					return transient
				}

				return nil
			}, func(e error) bool { return errors.Is(e, transient) }, func() error {
				if tc.detach && calls > 0 {
					return disconnect
				}

				return nil
			})
			if calls != tc.calls || (err == nil) != tc.ok {
				t.Fatal(err, calls)
			}
		})
	}
}
func TestSIPrewriteReadRetryPolicy(t *testing.T) {
	transient := errors.New("Win32 error31")
	other := errors.New("corrupt data")

	changed := errors.New("different NOR")
	for _, tc := range []struct {
		name                  string
		first, second, verify error
		calls, checks         int
		ok                    bool
	}{
		{"ordinary success", nil, nil, nil, 1, 0, true}, {"one transient", transient, nil, nil, 2, 1, true}, {"repeat transient", transient, transient, nil, 2, 1, false}, {"CRC mismatch", other, nil, nil, 1, 0, false}, {"identity changed", transient, nil, changed, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, checks := 0, 0

			result, e := siReadOnlyRetry(context.Background(), func() ([]byte, error) {
				calls++
				if calls == 1 {
					return []byte{1}, tc.first
				}

				return []byte{2}, tc.second
			}, func(e error) bool { return errors.Is(e, transient) }, func() error { checks++; return tc.verify })
			if calls != tc.calls || checks != tc.checks || (e == nil) != tc.ok {
				t.Fatal(e, calls, checks)
			}

			if tc.ok && calls == 2 && result[0] != 2 {
				t.Fatal("partial data retained")
			}
		})
	}
}
func TestSIPrewriteNoLoaderErrorMessage(t *testing.T) {
	e := flashSIOpenPrepared(context.Background(), "mock", nil, siFixtureImage(t, 0x3518), nil, nil, nil, nil, func(context.Context, string, func(siExchange, func(bool), func() error) error) error {
		return errors.New("readiness failure")
	})
	if e == nil || !strings.Contains(e.Error(), "public RAM loader not established") || !strings.Contains(e.Error(), "no flash erase/program") {
		t.Fatal(e)
	}
}
