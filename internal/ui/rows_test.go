package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

func TestReadyIsNextAfterNeedsYou(t *testing.T) {
	ready, waiting, idle := testkit.Sess("r", session.Ready, time.Hour), testkit.Sess("w", session.NeedsYou, time.Minute), testkit.Sess("i", session.Idle, time.Hour)
	cfg := testkit.TestConfig(t)
	if s := ui.NextWaiting(config.BuildListing([]*session.Session{idle, ready, waiting}, cfg, config.Filter{}, testkit.T0)); s != waiting {
		t.Errorf("next = %v", s)
	}
	if s := ui.NextWaiting(config.BuildListing([]*session.Session{idle, ready}, cfg, config.Filter{}, testkit.T0)); s != ready {
		t.Errorf("next = %v", s)
	}
	if s := ui.NextWaiting(config.BuildListing([]*session.Session{idle}, cfg, config.Filter{}, testkit.T0)); s != nil {
		t.Errorf("next = %v", s)
	}
	ready.Since = testkit.T0.Add(-100 * time.Hour)
	if l := config.BuildListing([]*session.Session{ready}, cfg, config.Filter{}, testkit.T0); l.Hidden != 0 {
		t.Error("the idle cutoff must not hide something you have not seen")
	}
}

func TestCountsShowInRowsOnlyWhenThereAreAny(t *testing.T) {
	s := testkit.Sess("task", session.Ready, time.Minute)
	s.Tree = &git.Checkout{Root: `C:\r`, Branch: "feat/login"}
	k := session.NewCounter()
	k.Run = func(context.Context, *git.Checkout) (git.LineCount, error) {
		return git.LineCount{Added: 120, Deleted: 8}, nil
	}
	rows := []*session.Session{s, testkit.Sess("other", session.Idle, 0)}
	k.Fill(rows)
	if e := ui.ExtrasOf(rows); !e.Branch || e.Changes {
		t.Errorf("before counting: %+v", e)
	}
	<-k.Update(rows)
	k.Fill(rows)
	row := ansi.Strip(ui.RenderRow(s, 1, 120, false, testkit.T0, ui.ExtrasOf(rows)))
	for _, want := range []string{"feat/login", "+120 -8", "◆ ready"} {
		if !strings.Contains(row, want) {
			t.Errorf("%q is missing in %q", want, row)
		}
	}
	calls := 0
	k.Run = func(context.Context, *git.Checkout) (git.LineCount, error) { calls++; return git.LineCount{}, nil }
	<-k.Update(rows)
	if calls != 0 {
		t.Error("counted again too soon")
	}
	s.Tree = &git.Checkout{Root: `C:\r`, Branch: "another"}
	<-k.Update(rows)
	if calls != 1 {
		t.Error("another branch needs a new count")
	}
}
