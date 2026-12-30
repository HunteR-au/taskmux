package discover

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"taskmux/internal/session"
)

// FindSession accepts a full name, a branch or the start of an ID.
func FindSession(sessions []*session.Session, target string) (*session.Session, error) {
	var found []*session.Session
	for _, s := range sessions {
		if strings.EqualFold(s.Name, target) || s.ID == target || s.Key() == target ||
			(len(target) >= 4 && strings.HasPrefix(s.ID, target)) {
			found = append(found, s)
		}
	}
	if len(found) == 0 {
		for _, s := range sessions {
			if s.Branch() == target && target != "" {
				found = append(found, s)
			}
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no session named %q", target)
	case 1:
		return found[0], nil
	}
	var ids []string
	for _, s := range found {
		ids = append(ids, s.ID)
	}
	return nil, fmt.Errorf("%q matches %d sessions; use an ID: %s", target, len(found), strings.Join(ids, ", "))
}

// LiveSessions is for commands that need a session to act on.
func LiveSessions(ctx context.Context) (Snapshot, error) {
	snap := Collect(ctx)
	if snap.Failed() {
		return snap, errors.New(strings.Join(snap.Warnings, "; "))
	}
	return snap, nil
}
