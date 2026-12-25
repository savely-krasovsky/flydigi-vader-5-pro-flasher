package main

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsSIEntryPrivilegePreflight(t *testing.T) {
	called := false
	if err := withWindowsSIEntryPrivilege(func() bool { return false }, func() error { called = true; return nil }); err == nil || called || !strings.Contains(err.Error(), "Run as administrator") || !strings.Contains(err.Error(), "NOT been switched to BR23") {
		t.Fatalf("non-elevated process did not fail before transition: %v, callback=%t", err, called)
	}

	sentinel := errors.New("entry sentinel")
	if err := withWindowsSIEntryPrivilege(func() bool { return true }, func() error { called = true; return sentinel }); !errors.Is(err, sentinel) || !called {
		t.Fatalf("elevated process did not forward actual transition result: %v", err)
	}
}
