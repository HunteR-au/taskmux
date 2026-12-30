package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFork(t *testing.T) {
	const id = "0a1b2c3d-1111-2222-3333-444455556666"
	bin, home := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, "pi"))
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	for _, name := range []string{"claude", "codex", "pi", "gemini"} {
		put(t, filepath.Join(bin, name+".exe"), "")
	}
	put(t, filepath.Join(home, "claude", "projects", "C--x", id+".jsonl"), strings.Repeat(`{"type":"attachment"}`+"\n", 9000)+`{"type":"user"}`+"\n")
	put(t, filepath.Join(home, "claude", "projects", "C--x", "empty.jsonl"), `{"type":"attachment"}`+"\n")
	put(t, filepath.Join(home, "codex", "sessions", "2026", "12", "30", "rollout-2026-12-30T10-00-00-"+id+".jsonl"), "x")
	put(t, filepath.Join(home, "pi", "sessions", "--C--x--", "2026-12-30T10_"+id+".jsonl"), "x")

	try := func(s *Session, agent, task string) (*newWork, string) {
		w := &newWork{main: &checkout{Root: `C:\api`}, root: `C:\api.worktrees\x`, branch: "x", dirty: 2, fork: true}
		if s != nil {
			s.Pane = &Pane{Session: "work"}
			w.window = &window{agent: s}
		}
		if err := w.pickAgent(&Config{Agent: "gemini"}, agent, task); err != nil {
			return w, "error: " + err.Error()
		}
		return w, strings.ReplaceAll(strings.Join(w.argv, "|"), bin+`\`, "")
	}
	for _, c := range []struct {
		s     *Session
		agent string
		want  string
	}{
		{&Session{Agent: "claude", ID: id}, "", "claude.exe|--resume|" + id + "|--fork-session"},
		{&Session{Agent: "claude", ID: id}, "claude", "claude.exe|--resume|" + id + "|--fork-session"},
		{&Session{Agent: "codex", ID: id}, "", "codex.exe|fork|-C|.|" + id},
		{&Session{Agent: "pi", ID: id}, "", "pi.exe|--fork|" + id},
		{&Session{Agent: "pi", ID: "elsewhere", worked: true}, "", "pi.exe|--fork|elsewhere"},
		{nil, "", "error: --fork needs an agent"},
		{&Session{Agent: "claude", ID: id}, "pi", "error: --fork copies the conversation of 0a1b2c3d (claude), so it cannot start pi"},
		{&Session{Agent: "claude", ID: id}, noAgent, "error: --fork"},
		{&Session{Agent: "claude", ID: "empty", worked: true}, "", "error: empty has no conversation"},
		{&Session{Agent: "pi", ID: "new"}, "", "error: new has no conversation"},
		{&Session{Agent: "gemini", ID: id}, "", "error: taskmux cannot fork"},
		{&Session{Agent: "pi", ID: "pid-12-ab", PID: 12, found: true}, "", "error: taskmux does not know which conversation is open in pi; run taskmux setup pi"},
		{&Session{Agent: "codex", ID: "pid-12"}, "", "error: taskmux does not know"},
		{&Session{Agent: "claude", ID: "--help me"}, "", "error: claude does not say"},
	} {
		if _, got := try(c.s, c.agent, ""); got != c.want && !(strings.HasPrefix(c.want, "error") && strings.HasPrefix(got, c.want)) {
			t.Errorf("%+v with %q:\ngot  %s\nwant %s", c.s, c.agent, got, c.want)
		}
	}

	w, got := try(&Session{Agent: "claude", ID: id, Name: "Login", Status: Working}, "", "--now do this")
	for _, want := range []string{"--fork-session|This conversation continues in a separate git worktree, " + w.root + ", on branch x.", `do not change the ones in C:\api.`, "not committed there are not in the worktree.\n\n--now do this"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in %s", want, got)
		}
	}
	show := func(w *newWork) string {
		var out strings.Builder
		w.describe(&out, false)
		return out.String()
	}
	if s := show(w); !strings.Contains(s, "conversation in Login, which is still working") || strings.Contains(s, "still thinks") {
		t.Error(s)
	}
	w, _ = try(&Session{Agent: "claude", ID: id}, "", "")
	if s := show(w); !strings.Contains(s, `still thinks it works in C:\api; tell it to use `+w.root) || strings.Contains(s, "still working") {
		t.Error(s)
	}
}

func TestFileHas(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x")
	for _, n := range []int{0, 10, 1<<16 - 3, 1 << 16, 200000} {
		put(t, p, strings.Repeat("a", n)+"needle")
		if !fileHas(p, "needle") || fileHas(p, "needles") {
			t.Errorf("after %d", n)
		}
	}
	if fileHas(p+"no", "x") {
		t.Error("found in no file")
	}
}
