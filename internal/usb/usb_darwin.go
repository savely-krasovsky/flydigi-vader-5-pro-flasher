package usb

import "golang.org/x/sys/unix"

const PermissionHint = "allow the terminal in Privacy & Security > Input Monitoring, or run with sudo"

// The HID interfaces already carry the IDs of their USB device.
func CheckIdentity(string) error { return nil }

// Processes lists the names of the running programs.
func Processes() ([]string, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}

	names := make([]string, len(procs))
	for i := range procs {
		names[i] = unix.ByteSliceToString(procs[i].Proc.P_comm[:])
	}

	return names, nil
}
