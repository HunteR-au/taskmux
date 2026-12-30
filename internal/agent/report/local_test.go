package report

import (
	"strings"
	"testing"
)

func TestLocalFile(t *testing.T) {
	for path, want := range map[string]string{
		`C:\Users\me\.codex\sessions\a.jsonl`:     `C:\Users\me\.codex\sessions\a.jsonl`,
		`C:/x/a.jsonl`:                            `C:\x\a.jsonl`,
		`\\?\C:\Users\me\.codex\sessions\a.jsonl`: `C:\Users\me\.codex\sessions\a.jsonl`,
		// On another computer, which Windows would sign in to.
		`//host/share/a`: "", `\\host\share\a`: "", `\\?\UNC\host\share\a`: "", `//?/UNC/host/share/a`: "",
		// Devices and pipes.
		`//./pipe/x`: "", `\\.\pipe\x`: "", `C:\x\CON`: "", `C:\x\..\..\NUL`: "",
		// Not a full path.
		`a.jsonl`: "", `C:a.jsonl`: "", `\x\a.jsonl`: "", "": "",
		`C:\` + strings.Repeat("x", 2000): "",
	} {
		if got := localFile(path); got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
}
