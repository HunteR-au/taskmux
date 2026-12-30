package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/agent/names"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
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
		testkit.Put(t, filepath.Join(bin, name+".exe"), "")
	}
	testkit.Put(t, filepath.Join(home, "claude", "projects", "C--x", id+".jsonl"), strings.Repeat(`{"type":"attachment"}`+"\n", 9000)+`{"type":"user"}`+"\n")
	testkit.Put(t, filepath.Join(home, "claude", "projects", "C--x", "empty.jsonl"), `{"type":"attachment"}`+"\n")
	testkit.Put(t, filepath.Join(home, "codex", "sessions", "2026", "12", "30", "rollout-2026-12-30T10-00-00-"+id+".jsonl"), "x")
	testkit.Put(t, filepath.Join(home, "pi", "sessions", "--C--x--", "2026-12-30T10_"+id+".jsonl"), "x")

	try := func(s *session.Session, agent, task string) (*NewWork, string) {
		w := &NewWork{Main: &git.Checkout{Root: `C:\api`}, Root: `C:\api.worktrees\x`, Branch: "x", Dirty: 2, Fork: true}
		if s != nil {
			s.Pane = &psmux.Pane{Session: "work"}
			w.Window = &Window{Agent: s}
		}
		if err := w.PickAgent(context.Background(), &config.Config{Agent: "gemini"}, agent, task); err != nil {
			return w, "error: " + err.Error()
		}
		return w, strings.ReplaceAll(strings.Join(w.Argv, "|"), bin+`\`, "")
	}
	for _, c := range []struct {
		s     *session.Session
		agent string
		want  string
	}{
		{&session.Session{Agent: "claude", ID: id}, "", "claude.exe|--resume|" + id + "|--fork-session"},
		{&session.Session{Agent: "claude", ID: id}, "claude", "claude.exe|--resume|" + id + "|--fork-session"},
		{&session.Session{Agent: "codex", ID: id}, "", "codex.exe|fork|-C|.|" + id},
		{&session.Session{Agent: "pi", ID: id}, "", "pi.exe|--fork|" + id},
		{&session.Session{Agent: "pi", ID: "elsewhere", Worked: true}, "", "pi.exe|--fork|elsewhere"},
		{nil, "", "error: --fork needs an agent"},
		{&session.Session{Agent: "claude", ID: id}, "pi", "error: --fork copies the conversation of 0a1b2c3d (claude), so it cannot start pi"},
		{&session.Session{Agent: "claude", ID: id}, names.NoAgent, "error: --fork"},
		{&session.Session{Agent: "claude", ID: "empty", Worked: true}, "", "error: empty has no conversation"},
		{&session.Session{Agent: "pi", ID: "new"}, "", "error: new has no conversation"},
		{&session.Session{Agent: "gemini", ID: id}, "", "error: taskmux cannot fork"},
		{&session.Session{Agent: "pi", ID: "pid-12-ab", PID: 12, Found: true}, "", "error: taskmux does not know which conversation is open in pi; run taskmux setup pi"},
		{&session.Session{Agent: "codex", ID: "pid-12"}, "", "error: taskmux does not know"},
		{&session.Session{Agent: "claude", ID: "--help me"}, "", "error: claude does not say"},
	} {
		if _, got := try(c.s, c.agent, ""); got != c.want && !(strings.HasPrefix(c.want, "error") && strings.HasPrefix(got, c.want)) {
			t.Errorf("%+v with %q:\ngot  %s\nwant %s", c.s, c.agent, got, c.want)
		}
	}

	w, got := try(&session.Session{Agent: "claude", ID: id, Name: "Login", Status: session.Working}, "", "--now do this")
	for _, want := range []string{"--fork-session|This conversation continues in a separate git worktree, " + w.Root + ", on branch x.", `do not change the ones in C:\api.`, "not committed there are not in the worktree.\n\n--now do this"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in %s", want, got)
		}
	}
	show := func(w *NewWork) string {
		var out strings.Builder
		w.Describe(&out, false)
		return out.String()
	}
	if s := show(w); !strings.Contains(s, "conversation in Login, which is still working") || strings.Contains(s, "still thinks") {
		t.Error(s)
	}
	w, _ = try(&session.Session{Agent: "claude", ID: id}, "", "")
	if s := show(w); !strings.Contains(s, `still thinks it works in C:\api; tell it to use `+w.Root) || strings.Contains(s, "still working") {
		t.Error(s)
	}
}

func TestFileHas(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x")
	for _, n := range []int{0, 10, 1<<16 - 3, 1 << 16, 200000} {
		testkit.Put(t, p, strings.Repeat("a", n)+"needle")
		if !FileHas(p, "needle") || FileHas(p, "needles") {
			t.Errorf("after %d", n)
		}
	}
	if FileHas(p+"no", "x") {
		t.Error("found in no file")
	}
}

func TestConversationInAFolderWithABracket(t *testing.T) {
	const id = "0a1b2c3d-1111-2222-3333-444455556666"
	home := filepath.Join(t.TempDir(), "user [1]")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	testkit.Put(t, filepath.Join(home, "claude", "projects", "C--x", id+".jsonl"), `{"type":"user"}`+"\n")
	if !hasConversation(&session.Session{Agent: "claude", ID: id}) {
		t.Error("not found")
	}
}
