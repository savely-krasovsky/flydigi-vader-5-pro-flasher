package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// TokenElevation describes the effective process token, not mere membership
// in the Administrators group. IsElevated fails closed if the token query
// fails. No request for elevation or device I/O is made here.
func siWindowsProcessElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func requireWindowsSIAdmin(elevated bool) error {
	if !elevated {
		return errors.New("SI requires an elevated Administrator process on Windows. The controller has NOT been switched to BR23 by this operation. Close this process, open the trusted application or terminal using Run as administrator, approve UAC, then inspect and retry explicitly. No flash write attempted")
	}

	return nil
}

func preflightSINormalEntry() error { return requireWindowsSIAdmin(siWindowsProcessElevated()) }

// Check again at the actual transition boundary, shared by both full SI
// flash and standalone read-only backup. The callback never executes when
// the token lacks elevation.
func withWindowsSIEntryPrivilege(elevated func() bool, enter func() error) error {
	if err := requireWindowsSIAdmin(elevated()); err != nil {
		return err
	}

	return enter()
}
