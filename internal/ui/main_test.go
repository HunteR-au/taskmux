package ui_test

import (
	"os"
	"path/filepath"
	"testing"
)

// Under the name psmux.exe this test program stands in for psmux.
func TestMain(m *testing.M) {
	if exe, _ := os.Executable(); filepath.Base(exe) == "psmux.exe" {
		fakePsmux(os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}
