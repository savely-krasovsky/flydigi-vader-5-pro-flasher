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
		return errors.New("SI needs an elevated process on Windows: run the terminal as administrator and retry; the controller was not switched to BR23 mode and nothing was written to flash")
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
