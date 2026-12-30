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
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/doctor"
	"taskmux/internal/agent/report"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/ui"
	"taskmux/internal/worktree"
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
      --pr                     push it and open a pull or merge request page instead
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
      --wsl <distro>           in a distro of WSL instead of Windows
  taskmux setup psmux          add psmux keys for pick and go --next
  taskmux doctor               check what is installed, connected and reporting
  taskmux --version            print which version this is

Options:
  --all                include hidden sessions
  --psmux              only sessions in a psmux pane
  --agent a,b          only these agents
  --older-than 2h      hide sessions idle longer than this (0 = never)
  --json               print JSON (list only)
`

func main() {
	restore := platform.KeepInput(os.Stdin)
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
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version") {
		args[0] = "version"
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "", "ui":
		return runList(cmd == "ui", args)
	case "pick":
		return runPick(args)
	case "dock":
		return ui.RunDock(args)
	case "dock-list": // the two panes of the dock
		return ui.RunDockList(args)
	case "dock-view":
		return ui.RunDockView(args)
	case "go":
		return runGo(args)
	case "new":
		return worktree.RunNew(args)
	case "finish":
		return worktree.RunFinish(args)
	case "drop":
		return worktree.RunDrop(args)
	case "clean":
		return worktree.RunClean(args)
	case "cleanup": // finishes the job when a session ends itself
		return worktree.RunCleanup(args)
	case "pane": // runs in the panes that new makes
		return worktree.RunPane(args)
	case "diff":
		return worktree.RunDiff(args)
	case "hide":
		return runHide(args)
	case "unhide":
		return runUnhide(args)
	case "where": // the helper in a distro of WSL asks which pane it is in
		return json.NewEncoder(os.Stdout).Encode(report.Where())
	case "report":
		return report.RunReport(args, os.Stdin)
	case "setup":
		return connect.RunSetup(args)
	case "doctor":
		return doctor.RunDoctor(args)
	case "rules":
		return runRules(args)
	case "help":
		return flag.ErrHelp
	case "version":
		if len(args) > 0 {
			return errors.New("version takes no arguments")
		}
		fmt.Println(versionText())
		return nil
	}
	return fmt.Errorf("unknown command %q; try taskmux help", cmd)
}

func runPick(args []string) error {
	cfg, f, older, err := ui.ParseListArgs(args)
	if err != nil {
		return err
	}
	return (&ui.Model{Cfg: cfg, Filter: f, Older: older, Pick: true}).Run()
}

func runList(interactive bool, args []string) error {
	if interactive {
		cfg, f, older, err := ui.ParseListArgs(args)
		if err != nil {
			return err
		}
		return (&ui.Model{Cfg: cfg, Filter: f, Older: older}).Run()
	}
	cfg, f, _, asJSON, err := ui.ParseListOptions(args)
	if err != nil {
		return err
	}

	snap := discover.Collect(context.Background())
	for _, w := range snap.Warnings {
		fmt.Fprintln(os.Stderr, "taskmux: warning:", w)
	}
	if snap.Failed() {
		return errors.New("could not read any agent, so the list would be misleading")
	}
	now := time.Now()
	l := config.BuildListing(snap.Rows(), cfg, f, now)
	select {
	case <-session.Counts.Update(l.Rows()):
	case <-time.After(3 * time.Second): // a large repo; the list matters more
	}
	session.Counts.Fill(l.Rows())
	if asJSON {
		return printJSON(l)
	}
	width := ui.PipeWidth
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 1 {
		width = w - 1 // a full last column makes some terminals break the line
	}
	_, err = lipgloss.Println(ui.RenderList(l, width, f.All, now))
	return err
}

func printJSON(l config.Listing) error {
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
		WSL       string `json:"wsl,omitempty"`
		Repo      string `json:"repo,omitempty"`
		Branch    string `json:"branch,omitempty"`
		Worktree  string `json:"worktree,omitempty"` // its folder, when it is not the main checkout
		Added     int    `json:"lines_added,omitempty"`
		Deleted   int    `json:"lines_deleted,omitempty"`
		HiddenBy  string `json:"hidden_by,omitempty"`
	}
	rows := []row{}
	for _, s := range l.Rows() {
		r := row{Agent: s.Agent, SessionID: s.ID, Name: s.Name, Model: s.Model, Status: strings.ReplaceAll(s.Status.String(), " ", "_"), Reason: s.Reason, Seen: s.Seen, Cwd: s.Cwd, PID: s.PID, Host: s.Host, HiddenBy: s.Hidden}
		if s.WSL != "" {
			r.WSL = s.WSL // the pid is one of that distro, not of Windows
		}
		if !s.Since.IsZero() {
			r.Since = s.Since.UTC().Format(time.RFC3339)
		}
		if s.Pane != nil {
			r.Pane, r.Server = s.Pane.Target(), s.Pane.Server
		}
		if s.Tree != nil {
			r.Repo, r.Branch, r.Added, r.Deleted = s.Tree.Repo(), s.Tree.Branch, s.Changes.Added, s.Changes.Deleted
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

func runGo(args []string) error {
	fs := platform.NewFlags()
	next := fs.Bool("next", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *next == (fs.NArg() == 1) || fs.NArg() > 1 {
		return errors.New("use: taskmux go <name|id>, or taskmux go --next")
	}
	ctx := context.Background()
	snap, err := discover.LiveSessions(ctx)
	if err != nil {
		return err
	}
	var s *session.Session
	if *next {
		cfg, err := config.LoadConfig()
		if err != nil {
			return err
		}
		if s = ui.NextWaiting(config.BuildListing(snap.Rows(), cfg, config.Filter{Psmux: true}, time.Now())); s == nil {
			return errors.New("no agent in psmux needs you or is ready")
		}
	} else if s, err = discover.FindSession(snap.Rows(), fs.Arg(0)); err != nil {
		return err
	}
	// Typed in a psmux pane, "go" means this window. From elsewhere it means
	// the window used last.
	_, err = ui.GoTo(ctx, s, snap.Clients, psmux.ThisWindow(snap.Clients), false)
	if errors.Is(err, ui.ErrNoClient) {
		return fmt.Errorf("%w; attach with: psmux %s", err, strings.Join(psmux.Args(s.Pane.Server, []string{"attach", "-t", s.Pane.Session}), " "))
	}
	return err
}

func runHide(args []string) error {
	var r config.Rule
	fs := platform.NewFlags()
	fs.StringVar(&r.Name, "name", "", "")
	fs.StringVar(&r.Cwd, "cwd", "", "")
	fs.StringVar(&r.Agent, "agent", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 || (fs.NArg() == 1) == (r != config.Rule{}) {
		return errors.New("use: taskmux hide <name|id>, or one of --name, --cwd, --agent")
	}
	if fs.NArg() == 1 {
		snap, err := discover.LiveSessions(context.Background())
		if err != nil {
			return err
		}
		s, err := discover.FindSession(snap.Rows(), fs.Arg(0))
		if err != nil {
			return err
		}
		r = config.Rule{Session: s.Key(), Label: s.Name}
	}
	if !r.Valid() {
		return errors.New("use only one of --name, --cwd, --agent")
	}
	if r.Cwd != "" {
		abs, err := filepath.Abs(r.Cwd)
		if err != nil {
			return err
		}
		r.Cwd = abs
	}
	if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(r) }); err != nil {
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
	cfg, cerr := config.LoadConfig()
	if cerr != nil {
		return cerr
	}
	if err != nil || n < 1 || n > len(cfg.Rules) {
		return fmt.Errorf("no rule %s; see taskmux rules", args[0])
	}
	gone := cfg.Rules[n-1]
	if _, err := config.UpdateConfig(func(c *config.Config) { c.RemoveRules(func(r config.Rule) bool { return r == gone }) }); err != nil {
		return err
	}
	fmt.Println("No longer hiding", gone)
	return nil
}

func runRules(args []string) error {
	if len(args) > 0 {
		return errors.New("rules takes no arguments")
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	for i, r := range cfg.Rules {
		fmt.Printf("%2d  %s\n", i+1, r)
	}
	if len(cfg.Rules) == 0 {
		fmt.Println("No hide rules.")
	}
	if cfg.Cutoff > 0 {
		fmt.Printf("Sessions idle over %s are also hidden (idle_cutoff).\n", cfg.IdleCutoff)
	}
	return nil
}
