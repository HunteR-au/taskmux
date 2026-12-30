// Command taskmux shows which coding agents need you and where they are in
// psmux.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
)

const usage = `taskmux - see which coding agents need you

  taskmux [options]            print the list once
  taskmux ui [options]         open the interactive list
  taskmux dock [left|right|top|bottom] [options]
                               list on one edge, chosen agent in the rest
  taskmux pick [options]       choose one agent, then close; for a psmux popup
  taskmux go <name|id>         switch psmux to a session
  taskmux new <branch>         start work: a worktree with its own psmux session
      --task <text>            what the agent should do
      --fork                   go on with a copy of the conversation of the agent
                               that is open in the main checkout
      --agent <name>           which agent, or none
      --from <branch|commit>   where to start; otherwise the main checkout
      --with-changes           move the uncommitted changes there
      --dry-run                only show what would happen
  taskmux finish [branch]      merge it, then remove the worktree, its session
                               and the branch; without a name, in this folder
      --pr                     push it and open a pull request page instead
  taskmux drop [branch]        remove it without merging; asks first
  taskmux clean                offer to remove worktrees that are merged
      --yes                    do not ask; for drop and clean
  taskmux go --next            switch to the session that has waited longest
  taskmux diff [branch|name]   show what changed since the branch began;
                               without a name, in this folder

  taskmux hide <name|id>       hide one session
  taskmux hide --name <glob>   hide sessions by name, now and in future
  taskmux hide --cwd <folder>  hide sessions in a folder
  taskmux hide --agent <name>  hide an agent
  taskmux rules                list hide rules
  taskmux unhide <number>      remove a hide rule

  taskmux setup                show which agents are connected
  taskmux setup <agent>        connect one; undo with --remove
  taskmux setup psmux          add psmux keys for pick and go --next
  taskmux doctor               check what is installed, connected and reporting

Options:
  --all                include hidden sessions
  --psmux              only sessions in a psmux pane
  --agent a,b          only these agents
  --older-than 2h      hide sessions idle longer than this (0 = never)
  --json               print JSON (list only)
`

func main() {
	restore := keepInput(os.Stdin)
	err := run(os.Args[1:])
	restore()
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "taskmux:", err)
			os.Exit(1)
		}
		fmt.Print(usage)
	}
}

func run(args []string) error {
	cmd := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "", "ui":
		return runList(cmd == "ui", args)
	case "pick":
		return runPick(args)
	case "dock":
		return runDock(args)
	case "dock-list": // the two panes of the dock
		return runDockList(args)
	case "dock-view":
		return runDockView(args)
	case "go":
		return runGo(args)
	case "new":
		return runNew(args)
	case "finish":
		return runFinish(args)
	case "drop":
		return runDrop(args)
	case "clean":
		return runClean(args)
	case "cleanup": // finishes the job when a session ends itself
		return runCleanup(args)
	case "pane": // runs in the panes that new makes
		return runPane(args)
	case "diff":
		return runDiff(args)
	case "hide":
		return runHide(args)
	case "unhide":
		return runUnhide(args)
	case "report":
		return runReport(args, os.Stdin)
	case "setup":
		return runSetup(args)
	case "doctor":
		return runDoctor(args)
	case "rules":
		return runRules(args)
	case "help":
		return flag.ErrHelp
	}
	return fmt.Errorf("unknown command %q; try taskmux help", cmd)
}

func runPick(args []string) error {
	cfg, f, older, err := parseListArgs(args)
	if err != nil {
		return err
	}
	return (&model{cfg: cfg, filter: f, older: older, pick: true}).run()
}

func newFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("taskmux", flag.ContinueOnError)
	fs.SetOutput(new(strings.Builder)) // main prints errors and usage
	return fs
}

// parseListArgs reads the options that ui, dock and pick share.
func parseListArgs(args []string) (cfg *Config, f Filter, older string, err error) {
	cfg, f, older, asJSON, err := parseListOptions(args)
	if err == nil && asJSON {
		err = errors.New("--json works only with the printed list")
	}
	return cfg, f, older, err
}

func parseListOptions(args []string) (cfg *Config, f Filter, olderThan string, asJSON bool, err error) {
	fs := newFlags()
	fs.BoolVar(&f.All, "all", false, "")
	fs.BoolVar(&f.Psmux, "psmux", false, "")
	agents := fs.String("agent", "", "")
	older := fs.String("older-than", "", "")
	fs.BoolVar(&asJSON, "json", false, "")
	if err := fs.Parse(args); err != nil {
		return nil, f, "", false, err
	}
	if fs.NArg() > 0 {
		return nil, f, "", false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	for _, a := range strings.Split(*agents, ",") {
		if a = strings.TrimSpace(a); a != "" {
			f.Agents = append(f.Agents, a)
		}
	}
	if *older != "" {
		if _, err := parseAge(*older); err != nil {
			return nil, f, "", false, err
		}
	}
	cfg, err = loadWithCutoff(*older)
	return cfg, f, *older, asJSON, err
}

func runList(ui bool, args []string) error {
	if ui {
		cfg, f, older, err := parseListArgs(args)
		if err != nil {
			return err
		}
		return (&model{cfg: cfg, filter: f, older: older}).run()
	}
	cfg, f, _, asJSON, err := parseListOptions(args)
	if err != nil {
		return err
	}

	snap := collect(context.Background())
	for _, w := range snap.Warnings {
		fmt.Fprintln(os.Stderr, "taskmux: warning:", w)
	}
	if snap.failed() {
		return errors.New("could not read any agent, so the list would be misleading")
	}
	now := time.Now()
	l := buildListing(snap.rows(), cfg, f, now)
	select {
	case <-counts.update(l.Rows()):
	case <-time.After(3 * time.Second): // a large repo; the list matters more
	}
	counts.fill(l.Rows())
	if asJSON {
		return printJSON(l)
	}
	width := pipeWidth
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 1 {
		width = w - 1 // a full last column makes some terminals break the line
	}
	_, err = lipgloss.Println(renderList(l, width, f.All, now))
	return err
}

// loadWithCutoff loads the config for showing a list, with --older-than taking
// precedence.
func loadWithCutoff(older string) (*Config, error) {
	cfg, err := loadConfig()
	if err == nil && older != "" {
		err = cfg.setCutoff(older)
	}
	if err == nil {
		useColors(cfg.Colors)
	}
	return cfg, err
}

func printJSON(l Listing) error {
	type row struct {
		Agent     string `json:"agent"`
		SessionID string `json:"session_id"`
		Name      string `json:"name"`
		Model     string `json:"model,omitempty"`
		Status    string `json:"status"`
		Reason    string `json:"reason,omitempty"`
		Seen      bool   `json:"seen_on_screen,omitempty"`
		Since     string `json:"since,omitempty"`
		Cwd       string `json:"cwd"`
		PID       uint32 `json:"pid,omitempty"`
		Pane      string `json:"pane,omitempty"`
		Server    string `json:"psmux_server,omitempty"`
		Host      string `json:"host,omitempty"`
		Repo      string `json:"repo,omitempty"`
		Branch    string `json:"branch,omitempty"`
		Worktree  string `json:"worktree,omitempty"` // its folder, when it is not the main checkout
		Added     int    `json:"lines_added,omitempty"`
		Deleted   int    `json:"lines_deleted,omitempty"`
		HiddenBy  string `json:"hidden_by,omitempty"`
	}
	rows := []row{}
	for _, s := range l.Rows() {
		r := row{Agent: s.Agent, SessionID: s.ID, Name: s.Name, Model: s.Model, Status: strings.ReplaceAll(s.Status.String(), " ", "_"), Reason: s.Reason, Seen: s.seen, Cwd: s.Cwd, PID: s.PID, Host: s.Host, HiddenBy: s.Hidden}
		if !s.Since.IsZero() {
			r.Since = s.Since.UTC().Format(time.RFC3339)
		}
		if s.Pane != nil {
			r.Pane, r.Server = s.Pane.Target(), s.Pane.Server
		}
		if s.Tree != nil {
			r.Repo, r.Branch, r.Added, r.Deleted = s.Tree.repo(), s.Tree.Branch, s.Changes.added, s.Changes.deleted
			if s.Tree.Linked {
				r.Worktree = s.Tree.Root
			}
		}
		rows = append(rows, r)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}

// findSession accepts a full name, a branch or the start of an ID.
func findSession(sessions []*Session, target string) (*Session, error) {
	var found []*Session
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

// liveSessions is for commands that need a session to act on.
func liveSessions(ctx context.Context) (Snapshot, error) {
	snap := collect(ctx)
	if snap.failed() {
		return snap, errors.New(strings.Join(snap.Warnings, "; "))
	}
	return snap, nil
}

func runGo(args []string) error {
	fs := newFlags()
	next := fs.Bool("next", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *next == (fs.NArg() == 1) || fs.NArg() > 1 {
		return errors.New("use: taskmux go <name|id>, or taskmux go --next")
	}
	ctx := context.Background()
	snap, err := liveSessions(ctx)
	if err != nil {
		return err
	}
	var s *Session
	if *next {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		if s = nextWaiting(buildListing(snap.rows(), cfg, Filter{Psmux: true}, time.Now())); s == nil {
			return errors.New("no agent in psmux needs you or is ready")
		}
	} else if s, err = findSession(snap.rows(), fs.Arg(0)); err != nil {
		return err
	}
	// Typed in a psmux pane, "go" means this window. From elsewhere it means
	// the window used last.
	_, err = goTo(ctx, s, snap.Clients, thisWindow(snap.Clients), false)
	if errors.Is(err, errNoClient) {
		return fmt.Errorf("%w; attach with: psmux %s", err, strings.Join(psmuxArgs(s.Pane.Server, []string{"attach", "-t", s.Pane.Session}), " "))
	}
	return err
}

// nextWaiting is the session that has needed you longest, or else has been
// ready longest.
func nextWaiting(l Listing) *Session {
	for _, g := range l.Groups { // in that order
		if g.Status == NeedsYou || g.Status == Ready {
			return g.Rows[0]
		}
	}
	return nil
}

var errNotSwitched = errors.New("psmux did not switch the window; try again")

var errNoClient = errors.New("no psmux window is open to switch")

func notInPane(s *Session) error {
	where := "is not in a psmux pane"
	if s.Status == NoAgent {
		where = "has no agent and no psmux pane; it is in " + s.Cwd
	}
	if s.Host != "" {
		where = "is a " + s.Host + " session, not in a psmux pane"
	}
	return fmt.Errorf("%s %s", s.Label(), where)
}

// goTo switches a psmux window to the session's pane.
func goTo(ctx context.Context, s *Session, clients []Client, chosen string, skipOwn bool) (Client, error) {
	if s.Pane == nil {
		return Client{}, notInPane(s)
	}
	server, session, in := ownClient()
	var c Client
	for range 2 {
		// Ask again which session each window shows: only the server of that
		// session can switch it, and it changes with every switch.
		var now []Client
		var cerr error
		var wg sync.WaitGroup
		wg.Go(func() { now, cerr = listClients(ctx, s.Pane.Server) })
		p, err := currentPane(ctx, s.Pane)
		wg.Wait()
		if err != nil {
			return Client{}, err
		}
		if cerr == nil {
			clients = now
		}
		var ok bool
		if c, ok = chooseClient(clients, p.Server, chosen, server, session, in && skipOwn); !ok {
			return Client{}, errNoClient
		}
		if err := switchClient(ctx, c, p); err != nil {
			return c, err
		}
		if switched(ctx, c, p, 5) {
			markSeen(s, time.Now())
			return c, nil
		}
	}
	return c, errNotSwitched
}

func runHide(args []string) error {
	var r Rule
	fs := newFlags()
	fs.StringVar(&r.Name, "name", "", "")
	fs.StringVar(&r.Cwd, "cwd", "", "")
	fs.StringVar(&r.Agent, "agent", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 || (fs.NArg() == 1) == (r != Rule{}) {
		return errors.New("use: taskmux hide <name|id>, or one of --name, --cwd, --agent")
	}
	if fs.NArg() == 1 {
		snap, err := liveSessions(context.Background())
		if err != nil {
			return err
		}
		s, err := findSession(snap.rows(), fs.Arg(0))
		if err != nil {
			return err
		}
		r = Rule{Session: s.Key(), Label: s.Name}
	}
	if !r.valid() {
		return errors.New("use only one of --name, --cwd, --agent")
	}
	if r.Cwd != "" {
		abs, err := filepath.Abs(r.Cwd)
		if err != nil {
			return err
		}
		r.Cwd = abs
	}
	if _, err := updateConfig(func(c *Config) { c.addRule(r) }); err != nil {
		return err
	}
	fmt.Println("Hiding", r)
	return nil
}

func runUnhide(args []string) error {
	if len(args) != 1 {
		return errors.New("use: taskmux unhide <number>; see taskmux rules")
	}
	n, err := strconv.Atoi(args[0])
	cfg, cerr := loadConfig()
	if cerr != nil {
		return cerr
	}
	if err != nil || n < 1 || n > len(cfg.Rules) {
		return fmt.Errorf("no rule %s; see taskmux rules", args[0])
	}
	gone := cfg.Rules[n-1]
	if _, err := updateConfig(func(c *Config) { c.removeRules(func(r Rule) bool { return r == gone }) }); err != nil {
		return err
	}
	fmt.Println("No longer hiding", gone)
	return nil
}

func runRules(args []string) error {
	if len(args) > 0 {
		return errors.New("rules takes no arguments")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	for i, r := range cfg.Rules {
		fmt.Printf("%2d  %s\n", i+1, r)
	}
	if len(cfg.Rules) == 0 {
		fmt.Println("No hide rules.")
	}
	if cfg.cutoff > 0 {
		fmt.Printf("Sessions idle over %s are also hidden (idle_cutoff).\n", cfg.IdleCutoff)
	}
	return nil
}
