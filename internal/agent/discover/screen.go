package discover

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
)

// Hooks do not tell everything: most agents have none for the moment that you
// approve, refuse or interrupt something. While an agent says that it is
// working or waiting, the bottom of its pane is compared with texts that the
// agent is known to show. What is seen there and not reported is marked "~",
// because an update of the agent can change its texts.

// screenRules are the texts of one agent. They only say something about the
// last part of the screen, below the conversation.
type screenRules struct {
	permission *regexp.Regexp // a permission prompt is open
	question   *regexp.Regexp // a question is open
	busy       *regexp.Regexp // it is working
	ready      *regexp.Regexp // it can take a prompt; also shown while busy
}

var Screens = map[string]screenRules{
	// 1.6.4, from the texts in the program; not seen on a screen. Questions
	// have a hook, and their text is not known.
	"antigravity": {
		permission: regexp.MustCompile(`Do you want to proceed\?|Yes, allow once`),
		busy:       regexp.MustCompile(`(?i)esc to (cancel|interrupt)`),
		ready:      regexp.MustCompile(`\? for shortcuts`),
	},
	// 2026.12.23, from the texts in the program; not seen on a screen. This
	// is the only source for its prompts.
	"cursor": {
		permission: regexp.MustCompile(`(?s)(Run this (command|MCP tool)|(Delete|Write to|Read) this file|Allow this web (search|fetch)|Proceed with this edit)[^?\n]*\?.*\((y|esc or n)\)`),
		question:   regexp.MustCompile(`Answer questions \(Enter to|Enter to select/next, Esc to skip`),
		busy:       regexp.MustCompile(`ctrl\+c to stop`),
		ready:      regexp.MustCompile(`Add a follow-up|Plan, search, build anything`),
	},
	// 0.180.0. Interrupting has a hook, so there is no need for ready.
	"codex": {
		permission: regexp.MustCompile(`(?i)press enter to confirm or esc to|enter to submit \| esc to cancel`),
		question:   regexp.MustCompile(`(?i)enter to submit answer`),
		busy:       regexp.MustCompile(`(?i)\(\d[\dhms ]* • esc to interrupt\)`),
	},
	// 1.0.129
	"copilot": {
		permission: regexp.MustCompile(`· awaiting approval|(?s)│ Do you want to .*│ [❯ ] \d\. .*esc to cancel`),
		question:   regexp.MustCompile(`Copilot needs information|· esc cancel`),
		busy:       regexp.MustCompile(`(ctrl\+c|esc) interrupt`),
		ready:      regexp.MustCompile(`/ commands · \? help`),
	},
	// 0.74.1
	"gemini": {
		permission: regexp.MustCompile(`(?m)^│ [● ] \d+\. No(, suggest changes)? \(esc\)`),
		question:   regexp.MustCompile(`(?m)^│ Enter to (select|submit) · .*Esc to cancel`),
		busy:       regexp.MustCompile(`\(esc to cancel, \d`),
		ready:      regexp.MustCompile(`Type your message or @|\? for shortcuts`),
	},
}

const (
	ScreenLines = 30                      // how much of the screen counts as its bottom
	screenGrace = 1500 * time.Millisecond // how long a new report is left alone
)

// bottom is the last part of a screen, without empty lines.
func bottom(screen string) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n") {
		if l = strings.TrimRight(l, " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines[max(0, len(lines)-ScreenLines):], "\n")
}

func shows(re *regexp.Regexp, text string) bool { return re != nil && re.MatchString(text) }

// Look compares the screen with what the agent reported. An empty state means
// that they agree. It is not sure when the screen shows something else, such
// as a menu. seen is the state that an earlier look found.
func (r screenRules) Look(reported, seen, screen string) (state, reason string, sure bool) {
	text := bottom(screen)
	permission, asks := shows(r.permission, text), shows(r.question, text)
	switch {
	case permission || asks:
		state, reason = "waiting", report.Question
		if permission {
			reason = report.PermissionPrompt
		}
	case shows(r.busy, text):
		state = "working"
	case shows(r.ready, text):
		state = "idle"
	case seen == "waiting": // a prompt that was seen earlier is gone
		return "", "", true
	default:
		return "", "", false
	}
	if state == reported {
		return "", "", true
	}
	return state, reason, true
}

// checkScreens looks at the panes of agents that are working or waiting, and
// notes in their records what their hooks did not report.
func checkScreens(ctx context.Context, sessions []*session.Session, now time.Time) (changed bool) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	limit := make(chan struct{}, 4)
	for _, s := range sessions {
		rules, ok := Screens[s.Agent]
		if !ok || s.File == "" || s.Pane == nil {
			continue
		}
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			r, err := report.ReadRecord(s.File)
			if err != nil || r.State == "idle" || r.Reason == report.Question && rules.question == nil || now.Sub(time.UnixMilli(r.Changed)) < screenGrace {
				return
			}
			screen, err := psmux.Run(ctx, s.Pane.Server, "capture-pane", "-p", "-t", s.Pane.Target())
			if err != nil || strings.TrimSpace(screen) == "" {
				return
			}
			seen := ""
			if r.Screen != nil {
				seen = r.Screen.State
			}
			state, reason, sure := rules.Look(r.State, seen, screen)
			if sure && NoteScreen(s.File, r, state, reason, now) {
				mu.Lock()
				changed = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return changed
}

// NoteScreen stores what was seen, unless the agent reported something since.
func NoteScreen(path string, seen report.Record, state, reason string, now time.Time) bool {
	same := seen.Screen == nil && state == "" ||
		seen.Screen != nil && seen.Screen.State == state && seen.Screen.Reason == reason
	if same {
		return false
	}
	unlock := platform.LockReports()
	defer unlock()
	// Any report since changes something in the record, also one that says
	// the same status again: a second question, for example.
	r, err := report.ReadRecord(path)
	if err != nil || !reflect.DeepEqual(r, seen) {
		return false
	}
	r.Screen = nil
	if state != "" {
		r.Screen = &report.Part{State: state, Reason: reason, At: now.UnixNano()}
	}
	return report.SaveRecord(path, r) == nil
}
