package discover

import (
	"os"
	"path/filepath"
	"testing"

	"taskmux/internal/session"
)

func TestModelName(t *testing.T) {
	for model, want := range map[string]string{
		"":                          "-",
		"claude-opus-5-6":           "opus-5-6",
		"claude-haiku-4-5-20251001": "haiku-4-5",
		"anthropic/claude-sonnet-5": "sonnet-5",
		"gpt-5.2-codex":             "gpt-5.2-codex",
	} {
		if got := (&session.Session{Model: model}).ModelName(); got != want {
			t.Errorf("%q: got %q, want %q", model, got, want)
		}
	}
}

func TestClaudeModel(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "projects", "some-project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := `{"type":"assistant","message":{"model":"claude-sonnet-5-6"}}
{"type":"assistant","message":{"model":"claude-opus-5-6"}}
{"type":"assistant","isSidechain":true,"message":{"model":"claude-haiku-5-5"}}
{"type":"assistant","message":{"model":"<synthetic>"}}
`
	if err := os.WriteFile(filepath.Join(project, "abc.jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ClaudeModel(dir, "abc"); got != "claude-opus-5-6" {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"missing", "*", ""} {
		if got := ClaudeModel(dir, id); got != "" {
			t.Errorf("%q: got %q", id, got)
		}
	}
}
