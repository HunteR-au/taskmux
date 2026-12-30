package main

import (
	"runtime/debug"
	"strings"
)

// version is set by build.ps1, to the tag of a release. A plain go build
// leaves it, and then the commit says what was built.
var version = "dev"

// versionText is what taskmux --version prints.
func versionText() string {
	info, ok := debug.ReadBuildInfo()
	if version != "dev" || !ok {
		return "taskmux " + version
	}
	return "taskmux " + devVersion(info.Settings)
}

// devVersion names the commit of a build without a version, when go knew it.
func devVersion(settings []debug.BuildSetting) string {
	commit, changed := "", false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			changed = s.Value == "true"
		}
	}
	if commit == "" {
		return "dev"
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	if changed {
		commit += ", with changes"
	}
	return "dev (" + strings.TrimSpace(commit) + ")"
}
