//go:build !windows

package si

// The existing Linux isolated-bus/root authorization guard remains in the
// platform entry code; do not broaden or alter other platform behavior.
func preflightEntry() error { return nil }
