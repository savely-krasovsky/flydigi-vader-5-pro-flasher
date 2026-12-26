//go:build !windows

package si

func siRetryablePrewriteRead(error) bool { return false }
