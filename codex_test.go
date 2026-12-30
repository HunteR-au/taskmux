package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/report"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestCodexEvents(t *testing.T) {
	type step struct {
		at    int64
		event string // name, optional :detail, optional @subagent
		want  string
	}
	for name, steps := range map[string][]step{
		"approved":              {{1, "SessionStart:startup", "idle"}, {2, "UserPromptSubmit", "working"}, {3, "PreModelRequest:sampling", "working"}, {4, "PermissionRequest", "waiting permission prompt"}, {5, "PreModelRequest:sampling", "working"}, {6, "Stop", "idle"}},
		"refused":               {{1, "UserPromptSubmit", "working"}, {2, "PermissionRequest", "waiting permission prompt"}, {3, "Interrupt", "idle"}},
		"question":              {{1, "UserPromptSubmit", "working"}, {2, "PreToolUse:request_user_input", "waiting question"}, {3, "PreModelRequest:sampling", "working"}},
		"failed turn":           {{1, "UserPromptSubmit", "working"}, {2, "PostModelRequest:failed", "idle"}},
		"failed, then retried":  {{1, "UserPromptSubmit", "working"}, {2, "PostModelRequest:failed", "idle"}, {3, "PreModelRequest:sampling", "working"}},
		"compacting":            {{1, "Stop", "idle"}, {2, "PreModelRequest:foreground_compaction", "idle"}, {3, "PostModelRequest:completed", "idle"}, {4, "SessionStart:compact", "idle"}},
		"compacting in a turn":  {{1, "UserPromptSubmit", "working"}, {2, "SessionStart:compact", "working"}},
		"arrives out of order":  {{2, "UserPromptSubmit", "working"}, {1, "SessionStart:startup", "working"}, {5, "Stop", "idle"}, {4, "PreModelRequest:sampling", "idle"}},
		"subagent asks":         {{1, "UserPromptSubmit", "working"}, {2, "PreModelRequest:sampling@k", "working"}, {3, "PermissionRequest@k", "waiting permission prompt"}, {4, "PreModelRequest:sampling", "waiting permission prompt"}, {5, "Stop", "waiting permission prompt"}, {6, "PreModelRequest:sampling@k", "working"}, {7, "SubagentStop@k", "idle"}},
		"new prompt clears old": {{1, "PermissionRequest@k", "waiting permission prompt"}, {2, "UserPromptSubmit", "working"}, {3, "Stop", "idle"}},
	} {
		t.Run(name, func(t *testing.T) {
			var r report.Record
			for _, s := range steps {
				rest, agent, _ := strings.Cut(s.event, "@")
				event, detail, _ := strings.Cut(rest, ":")
				r.Apply(report.CodexEvent{Event: event, AgentID: agent, Source: detail, ToolName: detail, Kind: detail, Status: detail}, s.at)
				if got := strings.TrimSpace(r.State + " " + r.Reason); got != s.want {
					t.Fatalf("after %s: %q, want %q", s.event, got, s.want)
				}
			}
		})
	}
}

func codexInput(session, event, extra string) *strings.Reader {
	return strings.NewReader(fmt.Sprintf(`{"session_id":%q,"cwd":"C:\\src\\app","hook_event_name":%q,"prompt":"SECRET","tool_input":{"command":"SECRET"}%s}`, session, event, extra))
}

func TestCodexReports(t *testing.T) {
	data := testkit.TestData(t)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("TMUX", "/tmp/psmux-1/default,1,0")
	t.Setenv("PSMUX_SESSION", "work")
	t.Setenv("TMUX_PANE", "%3")
	os.WriteFile(filepath.Join(home, "session_index.jsonl"), []byte(`{"id":"a","thread_name":"old"}`+"\n"+`{"id":"a","thread_name":"Fix it"}`+"\n"), 0o600)
	pid := uint32(os.Getpid())
	send := func(session, event string, at int64, shared bool, extra string) {
		t.Helper()
		if err := report.SaveCodex(codexInput(session, event, extra), pid, at, shared, t0); err != nil {
			t.Fatal(err)
		}
	}
	send("a", "UserPromptSubmit", 1, false, "")
	got := report.CollectReported()
	if len(got) != 1 || got[0].Name != "Fix it" || got[0].Status != session.Working || got[0].Cwd != `C:\src\app` || got[0].Reported == nil || got[0].Reported.ID != "%3" {
		t.Fatalf("got %+v", got)
	}
	files, _ := filepath.Glob(filepath.Join(data, "sessions", "*"))
	if b, _ := os.ReadFile(files[0]); bytes.Contains(b, []byte("SECRET")) {
		t.Errorf("prompts and commands must not be stored: %s", b)
	}

	send("a", "Stop", 2, false, "")
	send("b", "UserPromptSubmit", 3, false, "")
	if got = report.CollectReported(); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("an idle session the window has left should not be listed: %+v", got)
	}
	send("a", "PermissionRequest", 4, false, `,"agent_id":"k"`)
	if got = report.CollectReported(); len(got) != 2 {
		t.Error("a session that needs you must always be listed")
	}
	send("a", "SessionEnd", 5, false, "")
	send("b", "SessionEnd", 5, false, "")
	if got = report.CollectReported(); len(got) != 0 {
		t.Errorf("ended sessions remain: %+v", got)
	}

	send("c", "UserPromptSubmit", 6, true, "")
	if got = report.CollectReported(); len(got) != 1 || !got[0].Shared || got[0].Reported != nil {
		t.Errorf("a shared server's pane variables must not be used: %+v", got)
	}
	for _, bad := range []string{"", `..\..\x`, "a/b", strings.Repeat("x", 65)} {
		if report.SaveCodex(codexInput(bad, "Stop", ""), pid, 1, false, t0) == nil {
			t.Errorf("session ID %q should be refused", bad)
		}
	}
	if err := report.ReportCodex(codexInput("a", "Stop", ""), t0); err == nil {
		t.Error("a call that Codex did not make should be refused")
	}
}

func TestRefusedSubagentStopsWaiting(t *testing.T) {
	file := filepath.Join(t.TempDir(), "r.jsonl")
	r := report.Record{Parts: map[string]report.Part{"": {State: "idle", At: 1}, "k": {State: "waiting", Reason: "permission prompt", At: t0.UnixNano(), File: file}}}
	line := func(at time.Time, kind string) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":%q}}`+"\n", at.Format(time.RFC3339Nano), kind)
	}
	check := func(want, content string) {
		t.Helper()
		os.WriteFile(file, []byte(content), 0o600)
		// Windows leaves the time alone while Codex has the file open.
		os.Chtimes(file, t0.Add(-time.Hour), t0.Add(-time.Hour))
		r.State, r.Reason = report.Overall(r.Parts)
		r.CheckWaiting()
		if r.State != want {
			t.Errorf("state = %q, want %q", r.State, want)
		}
	}
	check("waiting", line(t0.Add(-time.Minute), "turn_aborted")+line(t0.Add(time.Second), "token_count")+`{"broken "turn_aborted"`+"\n")
	check("idle", line(t0.Add(time.Second), "turn_aborted"))
	if r.Changed != t0.Add(time.Second).UnixMilli() {
		t.Error("it has been idle since the refusal")
	}
}

func TestPlaceShared(t *testing.T) {
	a, b := &psmux.Pane{ID: "a", Path: `C:\src\App\`}, &psmux.Pane{ID: "b", Path: `C:\src\app`}
	place := func(windows []report.CodexWindow, prompted ...int64) (out []*psmux.Pane) {
		var ss []*session.Session
		for _, p := range prompted {
			ss = append(ss, &session.Session{Agent: "codex", Shared: true, Prompted: p, Cwd: `C:\src\app`})
		}
		report.PlaceShared(ss, windows)
		for _, s := range ss {
			out = append(out, s.Pane)
		}
		return out
	}
	if got := place([]report.CodexWindow{{Pane: a, Started: 5}}, 10); got[0] != a {
		t.Error("the only window in the folder should be found")
	}
	if got := place([]report.CodexWindow{{Pane: a, Started: 5}}, 10, 20); got[0] != nil || got[1] != a {
		t.Error("the session used last is the one on screen")
	}
	if got := place([]report.CodexWindow{{Pane: a, Started: 5}, {Pane: b, Started: 6}}, 10); got[0] != nil {
		t.Error("two possible windows must not be guessed between")
	}
	if got := place([]report.CodexWindow{{Pane: a, Started: 50}}, 10); got[0] != nil {
		t.Error("a window opened later does not show this session")
	}
	taken := &session.Session{Agent: "codex", Pane: a, Cwd: `C:\src\app`}
	s := &session.Session{Agent: "codex", Shared: true, Prompted: 10, Cwd: `C:\src\app`}
	if report.PlaceShared([]*session.Session{taken, s}, []report.CodexWindow{{Pane: a, Started: 5}}); s.Pane != nil {
		t.Error("a pane that belongs to another session is not free")
	}
}

func TestProcessInfo(t *testing.T) {
	table := map[uint32]platform.Process{5: {Parent: 4, Name: "taskmux.exe"}, 4: {Parent: 3, Name: "pwsh.exe"}, 3: {Parent: 2, Name: "Codex.exe"}, 2: {Parent: 1, Name: "codex.exe"}, 9: {Parent: 9, Name: "loop.exe"}}
	if p, child := platform.Ancestor(table, 5, report.CodexExe); p != 3 || child != 4 {
		t.Errorf("ancestor = %d, %d", p, child)
	}
	if p, _ := platform.Ancestor(table, 9, report.CodexExe); p != 0 {
		t.Error("no such ancestor")
	}
	args, err := platform.CommandLine(uint32(os.Getpid()))
	if err != nil || len(args) != len(os.Args) {
		t.Errorf("command line = %q (%v), want %q", args, err, os.Args)
	}
}

func TestCodexHooksFile(t *testing.T) {
	file, err := connect.CodexFile(`C:\tools\taskmux.exe`)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`C:\no such dir\taskmux.exe`, `C:\a&b\taskmux.exe`, `C:\a$(b)\taskmux.exe`, `C:\tools\other.exe`} {
		if c, err := connect.PlainExe(bad); err == nil {
			t.Errorf("%s gave %q", bad, c)
		}
	}
	elsewhere, _ := connect.CodexFile(`D:\new\taskmux.exe`)
	const other = `{"type":"command","command":"C:\\x\\nottaskmux.exe report codexx","timeout":5}`
	for _, src := range []string{
		"", "{}", `{"hooks":{}}`,
		"{\n  \"description\": \"mine\",\n  \"hooks\": {\n    \"Stop\": [ { \"hooks\": [ " + other + " ] } ],\n    \"PostToolUse\": [ { \"matcher\": \"Bash\", \"hooks\": [ " + other + " ] } ]\n  }\n}\n",
	} {
		added, changed, err := file.Add([]byte(src))
		if err != nil || !changed || !json.Valid(added) {
			t.Fatalf("%s: %s (%v)", src, added, err)
		}
		_, events, _, _ := file.Parse(added)
		if !file.UpToDate(events) || strings.Count(string(added), "nottaskmux") != strings.Count(src, "nottaskmux") {
			t.Errorf("added: %s", added)
		}
		if _, again, _ := file.Add(added); again {
			t.Error("adding twice must do nothing")
		}
		moved, changed, err := elsewhere.Add(added)
		if err != nil || !changed || bytes.Contains(moved, []byte(`tools`)) || strings.Count(string(moved), `D:\\new`) != len(connect.CodexHooks) {
			t.Errorf("moved: %s (%v)", moved, err)
		}
		removed, changed, err := file.Remove(moved)
		if err != nil || !changed || bytes.Contains(removed, []byte(`taskmux.exe report codex"`)) || strings.Count(string(removed), "nottaskmux") != strings.Count(src, "nottaskmux") {
			t.Errorf("removed: %s (%v)", removed, err)
		}
	}
	// Ours in one group with somebody else's.
	mixed := `{"hooks":{"Stop":[{"hooks":[` + other + `,{"type":"command","command":"C:\\t\\taskmux.exe report codex"}]}]}}`
	if out, _, err := file.Remove([]byte(mixed)); err != nil || string(out) != `{"hooks":{"Stop":[{"hooks":[`+other+`]}]}}` {
		t.Errorf("mixed: %s (%v)", out, err)
	}
	for _, bad := range []string{`{"hooks":[]}`, `{`, `[]`} {
		if _, _, err := file.Add([]byte(bad)); err == nil {
			t.Errorf("%s: want an error, not a changed file", bad)
		}
	}
}

func TestCodexSetupAfterMoving(t *testing.T) {
	apply := func(p connect.Plan, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range p.Steps {
			if err := s.Do(); err != nil {
				t.Fatal(err)
			}
		}
	}
	original := "{ \"hooks\" : {\r\n } }"
	for _, existing := range []bool{true, false} {
		testkit.TestData(t)
		dir := t.TempDir()
		file := filepath.Join(dir, "hooks.json")
		if existing {
			os.WriteFile(file, []byte(original), 0o600)
		}
		apply(connect.PlanCodex(dir, `C:\a\taskmux.exe`, false))
		apply(connect.PlanCodex(dir, `C:\b\taskmux.exe`, false))
		apply(connect.PlanCodex(dir, `C:\b\taskmux.exe`, true))
		b, err := os.ReadFile(file)
		if existing && string(b) != original || !existing && err == nil {
			t.Errorf("existing=%v: left %q", existing, b)
		}
	}
}
