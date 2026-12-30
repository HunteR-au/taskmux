package main

import (
	"errors"
	"os"
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-version"}, {"version"}} {
		if err := run(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if err := run([]string{"version", "x"}); err == nil {
		t.Error("version took an argument")
	}
	old := version
	defer func() { version = old }()
	version = "v1.2.3"
	if got := versionText(); got != "taskmux v1.2.3" {
		t.Errorf("got %q", got)
	}
	set := func(commit, changed string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs.revision", Value: commit}, {Key: "vcs.modified", Value: changed}}
	}
	for want, s := range map[string][]debug.BuildSetting{
		"dev":                              nil,
		"dev (0123456789ab)":               set("0123456789abcdef0123", "false"),
		"dev (0123456789ab, with changes)": set("0123456789abcdef0123", "true"),
	} {
		if got := devVersion(s); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestUnknownFlagsFail(t *testing.T) {
	if err := run([]string{"--nope"}); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Error("unknown flags must fail")
	}
}
