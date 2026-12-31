package si

import (
	"context"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

// newFakeLoader returns the shared SI loader fake over flash. Every command
// it receives also has to pass validateCommand.
func newFakeLoader(t *testing.T, flash []byte) *testkit.SILoader {
	t.Helper()

	l := testkit.NewSILoader(t, flash)
	l.Validate = func(out bool, c [16]byte, data []byte) error {
		return validateCommand(out, c, data, l.Armed)
	}

	return l
}

// fakeAccess attaches to the fake, with check as the attachment check.
func fakeAccess(l *testkit.SILoader, enable func(bool), check func() error) deviceAccess {
	if enable == nil {
		enable = l.Enable
	}

	if check == nil {
		check = func() error { return nil }
	}

	return func(_ context.Context, _ string, action deviceAction) error {
		return action(l.Exchange, enable, check)
	}
}
