//go:build !windows

package main

// The existing Linux isolated-bus/root authorization guard remains in the
// platform entry code; do not broaden or alter other platform behavior.
func preflightSINormalEntry() error { return nil }
