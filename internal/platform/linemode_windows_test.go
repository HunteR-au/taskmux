package platform_test

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"taskmux/internal/platform"
)

func TestLineMode(t *testing.T) {
	const line = windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT
	// Normal, left by psmux, left by another program, and with codes for keys.
	for _, mode := range []uint32{0x1f7, 0x1f0, 0x8, 0x3f0} {
		got := platform.LineMode(mode)
		if got&line != line || got&windows.ENABLE_VIRTUAL_TERMINAL_INPUT != 0 || got&0x1f0 != mode&0x1f0 {
			t.Errorf("%#x becomes %#x", mode, got)
		}
	}
	for _, in := range []any{nil, strings.NewReader("")} {
		platform.LineInput(in)() // not a console: nothing to do
		platform.KeepInput(in)()
	}
}
