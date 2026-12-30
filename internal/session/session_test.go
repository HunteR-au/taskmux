package session_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"taskmux/internal/psmux"
	"taskmux/internal/session"
)

func TestLabelAndLocationAreSafeToPrint(t *testing.T) {
	s := &session.Session{ID: strings.Repeat("é", 9) + "-rest"}
	if got := s.Label(); got != strings.Repeat("é", 8) || !utf8.ValidString(got) {
		t.Errorf("label %q", got)
	}
	s.Pane = &psmux.Pane{Session: "a\x1b[31mb\x07", Window: 1, Index: 2}
	if got := s.Location(); got != "a[31mb:1.2" {
		t.Errorf("location %q", got)
	}
	if got := s.Pane.Target(); !strings.Contains(got, "\x1b") {
		t.Errorf("the address for psmux must stay as it is: %q", got)
	}
}
