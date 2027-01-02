//go:build !windows

package out

import "os"

func enableColor(*os.File) bool { return os.Getenv("TERM") != "dumb" }
