package main

import "runtime/debug"

// Set by GoReleaser through -ldflags.
var buildVersion string

func toolVersion() string {
	if buildVersion != "" {
		return buildVersion
	}
	// "go install module@version" records the module version instead.
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}

	return "(devel)"
}
