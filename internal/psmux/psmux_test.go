package psmux_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"taskmux/internal/platform"
	"taskmux/internal/psmux"
)

func TestPsmuxEnvIsClean(t *testing.T) {
	for _, k := range []string{"TMUX", "TMUX_PANE", "PSMUX_SESSION", "PSMUX_POPUP", "PSMUX_CONFIG_FILE", "PSMUX_TARGET_SESSION"} {
		t.Setenv(k, "x")
	}
	if i := slices.IndexFunc(psmux.Env(), func(kv string) bool { return strings.HasSuffix(kv, "=x") }); i >= 0 {
		t.Error("left in:", psmux.Env()[i])
	}
}

func TestPopupServer(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"main": "10:1344", "x__main": "20:1344", "x____warm__": "30:1344", "old__main": "junk"} {
		os.WriteFile(filepath.Join(dir, name+".pid"), []byte(text), 0o600)
	}
	table := map[uint32]platform.Process{5: {Parent: 4}, 4: {Parent: 20}, 7: {Parent: 10}, 9: {Parent: 8}}
	for self, want := range map[uint32]string{5: "x true", 7: " true", 9: " false"} {
		server, ok := psmux.PopupServer(dir, "main", table, self)
		if got := server + " " + strconv.FormatBool(ok); got != want {
			t.Errorf("process %d: %q, want %q", self, got, want)
		}
	}
}
