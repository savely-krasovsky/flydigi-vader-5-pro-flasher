package si

import (
	"errors"

	"golang.org/x/sys/windows"
)

// processElevated tells whether the process runs elevated. Membership in the
// Administrators group alone is not enough.
func processElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func requireAdmin(elevated bool) error {
	if !elevated {
		return errors.New("SI requires an elevated Administrator process on Windows. The controller has NOT been switched to BR23 by this operation. Close this process, open the trusted application or terminal using Run as administrator, approve UAC, then inspect and retry explicitly. No flash write attempted")
	}

	return nil
}

func preflightEntry() error { return requireAdmin(processElevated()) }

// withAdmin calls enter only in an elevated process.
func withAdmin(elevated func() bool, enter func() error) error {
	if err := requireAdmin(elevated()); err != nil {
		return err
	}

	return enter()
}
