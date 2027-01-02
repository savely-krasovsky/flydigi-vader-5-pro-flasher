package si

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

// The tests run silent. A test that checks the messages captures them.
func TestMain(m *testing.M) {
	messages = io.Discard

	os.Exit(m.Run())
}

func captureMessages(t *testing.T) *bytes.Buffer {
	t.Helper()

	var b bytes.Buffer

	old := messages
	messages = &b

	t.Cleanup(func() { messages = old })

	return &b
}

// One retried read is announced, and only one.
func TestReadRetryIsAnnounced(t *testing.T) {
	const notice = "The SI read failed with a transient error. Reading once more from the start.\n"

	transient := errors.New("transient")

	for _, tc := range []struct {
		name   string
		errs   []error
		want   string
		wantOK bool
	}{
		{"clean read", []error{nil}, "", true},
		{"one transient error", []error{transient, nil}, notice, true},
		{"two transient errors", []error{transient, transient}, notice, false},
		{"other error", []error{errors.New("unplugged")}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := captureMessages(t)
			calls := 0

			_, err := readOnlyRetry(context.Background(), func() ([]byte, error) {
				calls++

				return nil, tc.errs[calls-1]
			}, func(err error) bool { return errors.Is(err, transient) }, func() error { return nil })
			if (err == nil) != tc.wantOK || calls != len(tc.errs) || got.String() != tc.want {
				t.Fatalf("err=%v calls=%d messages=%q", err, calls, got)
			}
		})
	}
}
