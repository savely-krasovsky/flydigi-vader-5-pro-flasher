package si

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsEntryPrivilegePreflight(t *testing.T) {
	called := false

	err := withAdmin(func() bool { return false }, func() error { called = true; return nil })
	if err == nil || called ||
		!strings.Contains(err.Error(), "run the terminal as administrator") ||
		!strings.Contains(err.Error(), "was not switched to BR23") {
		t.Fatalf("non-elevated process did not fail before transition: %v, callback=%t", err, called)
	}

	sentinel := errors.New("entry sentinel")
	if err := withAdmin(func() bool { return true }, func() error { called = true; return sentinel }); !errors.Is(err, sentinel) || !called {
		t.Fatalf("elevated process did not forward actual transition result: %v", err)
	}
}
