//go:build !windows

package main

func siRetryablePrewriteRead(error) bool { return false }
