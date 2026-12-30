// Package testkit holds what the tests of several packages share.
package testkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/git"
)

// GitDo runs git in dir, apart from the settings of this machine.
func GitDo(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.autocrlf=false", "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Env = git.Env("GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Put writes a file, and makes its folder.
func Put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRepo has a main checkout and a worktree on the branch feat/login.
func TestRepo(t *testing.T) (main, tree string) {
	t.Helper()
	dir := t.TempDir()
	if long, err := filepath.EvalSymlinks(dir); err == nil {
		dir = long
	}
	main, tree = filepath.Join(dir, "api [1]"), filepath.Join(dir, "api.worktrees", "feat-login")
	Put(t, filepath.Join(main, "a.txt"), "1\n2\n3\n")
	Put(t, filepath.Join(main, "web", "b.txt"), "b\n")
	Put(t, filepath.Join(main, ".gitignore"), "*.log\n")
	GitDo(t, main, "init", "-q", "-b", "main")
	GitDo(t, main, "config", "core.autocrlf", "false")
	GitDo(t, main, "config", "user.name", "t")
	GitDo(t, main, "config", "user.email", "t@example.invalid")
	GitDo(t, main, "add", ".")
	GitDo(t, main, "commit", "-qm", "first")
	GitDo(t, main, "worktree", "add", "-q", "-b", "feat/login", tree)
	return main, tree
}

// TestData points taskmux at an empty data folder, outside any psmux.
func TestData(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TASKMUX_DATA", dir)
	for _, v := range []string{"TMUX", "TMUX_PANE", "PSMUX_SESSION"} {
		t.Setenv(v, "")
	}
	return dir
}
