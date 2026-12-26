//go:build !windows

package si

func retryablePrewriteRead(error) bool { return false }
