package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"
)

// A session is ready when its agent has finished something that you have not
// looked at yet. For each session the folder "seen" holds an empty file whose
// time is when you last looked.

const (
	seenStart = "start"             // when taskmux began to keep track
	seenKeep  = 30 * 24 * time.Hour // after this, nothing counts as new
	// Keys you press while it finishes, such as Esc, count as looking.
	seenGrace = 2 * time.Second
)

func seenDir() (string, error) {
	dir, err := dataDir()
	return filepath.Join(dir, "seen"), err
}

func seenFile(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:12])
}

// markSeen notes that you looked at a session.
func markSeen(s *Session, at time.Time) {
	if dir, err := seenDir(); err == nil && s.ID != "" {
		_ = touch(filepath.Join(dir, seenFile(s.Key())), at)
	}
}

// touch sets a file's time, and makes the file if needed.
func touch(path string, at time.Time) error {
	if os.Chtimes(path, at, at) == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, at, at)
}

func modTime(path string) time.Time {
	if st, err := os.Stat(path); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}

// trackingSince is when taskmux began to keep track. What finished before
// that is not new.
func trackingSince(dir string, now time.Time) time.Time {
	path := filepath.Join(dir, seenStart)
	at := modTime(path)
	if !at.IsZero() {
		return at
	}
	_ = touch(path, now)
	return now
}

// forgetSeen removes notes that no longer matter.
func forgetSeen(now time.Time) {
	dir, err := seenDir()
	if err != nil {
		return
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if info, err := f.Info(); err == nil && f.Name() != seenStart && now.Sub(info.ModTime()) > seenKeep {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}

// markReady tells sessions that finished something new from idle ones. Only
// sessions in a psmux pane count, as taskmux cannot tell when you look at
// others.
func markReady(sessions []*Session, clients []Client, now time.Time) {
	dir, err := seenDir()
	if err != nil {
		return
	}
	start := trackingSince(dir, now)
	for _, s := range sessions {
		if s.Status == Ready {
			s.Status = Idle
		}
		if s.Status != Idle || !s.worked || s.Pane == nil || s.Since.Before(start) || now.Sub(s.Since) > seenKeep {
			continue
		}
		path := filepath.Join(dir, seenFile(s.Key()))
		if modTime(path).After(s.Since) {
			continue
		}
		if at := lookedAt(s.Pane, clients); at.Add(seenGrace).After(s.Since) {
			// Not the time of the key press, which can be just before.
			_ = touch(path, maxTime(at, s.Since.Add(time.Millisecond)))
			continue
		}
		s.Status = Ready
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// lookedAt is when you last used a psmux window that shows the pane.
func lookedAt(p *Pane, clients []Client) time.Time {
	var at int64
	if p.Active {
		for _, c := range clients {
			if c.Server == p.Server && c.Session == p.Session {
				at = max(at, c.Activity)
			}
		}
	}
	if at == 0 {
		return time.Time{}
	}
	return time.Unix(at, 0)
}
