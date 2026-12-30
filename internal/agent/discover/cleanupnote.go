package discover

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"taskmux/internal/git"
	"taskmux/internal/platform"
)

func CleanupFile() string {
	dir, err := platform.DataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "last-cleanup-problem.txt")
}

// NoteCleanup keeps what went wrong, because the helper has no window to say
// it in.
func NoteCleanup(root string, err error) {
	path := CleanupFile()
	if path == "" {
		return
	}
	if err != nil {
		if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
			_ = os.WriteFile(path, []byte(root+"\n"+platform.Clean(err.Error())+"\n"), 0o600)
		}
	} else if platform.SameFolder(git.ReadLine(path), root) {
		_ = os.Remove(path)
	}
}

// CleanupProblem is what went wrong the last time, for a day or until the
// folder is gone.
func CleanupProblem() string {
	path := CleanupFile()
	b, err := os.ReadFile(path)
	if path == "" || err != nil || time.Since(modTime(path)) > 24*time.Hour {
		return ""
	}
	root, text, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if left, _ := filepath.Glob(git.GlobEscape(root) + ".removing-*"); len(left) == 0 {
		if _, err := os.Stat(root); err != nil {
			return ""
		}
	}
	return platform.Clean("removing a worktree: " + text)
}
