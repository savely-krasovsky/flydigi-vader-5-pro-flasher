//go:build !windows

package si

// preflightEntry has nothing to check here: on Linux the entry code checks
// the privileges and the USB bus itself.
func preflightEntry() error { return nil }
