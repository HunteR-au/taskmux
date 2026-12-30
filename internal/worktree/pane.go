package worktree

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/wsl"
)

const NoWarm = "PSMUX_NO_WARM"

// taskArgs is how each agent takes a first prompt and then stays open.
var taskArgs = map[string][]string{
	"antigravity": {"-i"},
	"claude":      {},
	"codex":       {},
	"copilot":     {"-i"},
	"cursor":      {},
	"gemini":      {"-i"},
	"opencode":    {"--prompt"},
	"pi":          {},
}

// InstalledAgent picks an agent when none was chosen.
func InstalledAgent() string {
	if _, err := exec.LookPath("claude"); err == nil {
		return "claude"
	}
	for _, c := range connect.Connections {
		if c.Program != "" {
			if _, err := exec.LookPath(c.Program); err == nil {
				return c.Name
			}
		}
	}
	return ""
}

// The command line of a Windows program can have 32,767 characters, and ours
// is packed, which makes it a third longer.
const LongestTask = 12 << 10

// AgentCommand is the command that starts an agent, with or without a task.
// The options come before the task.
func AgentCommand(agent, task string, options ...string) ([]string, error) {
	program := names.Program(agent)
	if program == "" {
		return nil, errNoSuchAgent(agent)
	}
	path, err := exec.LookPath(program)
	if err != nil {
		return nil, fmt.Errorf("%s: not found on PATH", program)
	}
	argv, direct := unwrap(path)
	if task != "" && !direct {
		if _, known := taskArgs[agent]; known {
			return nil, fmt.Errorf("%s starts through a script that can change the text of a task; leave out --task", path)
		}
	}
	return withTask(agent, append(argv, options...), task)
}

func errNoSuchAgent(agent string) error {
	return fmt.Errorf("cannot start %q; choose one of claude, codex, opencode, gemini, copilot, pi, cursor, antigravity or none", agent)
}

// AgentCommandIn is AgentCommand for an agent in a distro of WSL. The helper
// there finds the program, as the user's shell would, so only its name is
// given. found are the agents that the distro has; nil when that is not known.
func AgentCommandIn(distro string, found []string, agent, task string, options ...string) ([]string, error) {
	program := names.Program(agent)
	if program == "" {
		return nil, errNoSuchAgent(agent)
	}
	if found != nil && !slices.Contains(found, agent) {
		return nil, fmt.Errorf("%s: not found in %s of WSL, where this agent would run", program, distro)
	}
	return withTask(agent, append([]string{program}, options...), task)
}

// withTask adds a task to the command that starts an agent.
func withTask(agent string, argv []string, task string) ([]string, error) {
	if task == "" {
		return argv, nil
	}
	first, known := taskArgs[agent]
	switch {
	case !known:
		return nil, fmt.Errorf("taskmux does not know how to give %s a task; leave out --task", agent)
	case len(task) > LongestTask:
		return nil, fmt.Errorf("the task is too long (over %d KB); put it in a file and name that file", LongestTask>>10)
	case strings.ContainsRune(task, 0):
		return nil, errors.New("the task has a character that cannot be passed on")
	}
	if strings.ContainsAny(task[:1], "-@") {
		task = " " + task // not an option or a file name
	}
	return append(append(argv, first...), task), nil
}

var npmShim = regexp.MustCompile(`"%(?:~dp0|dp0%)\\([^"%]+\.[cm]?js)"\s+%\*`)

// unwrap looks through the .cmd file that npm makes for a program. Text with
// quotes, percent signs or line breaks does not survive cmd.exe. direct is
// false when the program still starts through a script.
func unwrap(path string) (argv []string, direct bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" {
		return []string{path}, ext == ".exe"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return []string{path}, false
	}
	m := npmShim.FindSubmatch(b)
	if m == nil {
		return []string{path}, false
	}
	dir := filepath.Dir(path)
	script := filepath.Join(dir, string(m[1]))
	if _, err := os.Stat(script); err != nil {
		return []string{path}, false
	}
	node := filepath.Join(dir, "node.exe")
	if _, err := os.Stat(node); err != nil {
		if node, err = exec.LookPath("node"); err != nil {
			return []string{path}, false
		}
	}
	return []string{node, script}, true
}

// PaneJob is what `taskmux pane` does in a new pane: the setup commands or a
// program, and then a shell, so that the pane stays open.
type PaneJob struct {
	Setup   []string `json:"setup,omitempty"`
	SetupIn string   `json:"setup_in,omitempty"` // the folder for it
	Signal  string   `json:"signal,omitempty"`   // tells other panes how setup ended
	Wait    string   `json:"wait,omitempty"`     // waits for that
	Rename  bool     `json:"rename,omitempty"`   // the window is named after how setup ended

	Before []string `json:"before,omitempty"` // commands
	Run    []string `json:"run,omitempty"`
	Line   string   `json:"line,omitempty"` // a command, in place of Run
	Show   string   `json:"show,omitempty"` // Run, for people to read

	Venv   string            `json:"venv,omitempty"`
	Env    map[string]string `json:"env,omitempty"`
	Shell  string            `json:"shell,omitempty"`  // to type in; otherwise the default of psmux
	Distro string            `json:"distro,omitempty"` // for wsl.exe as that shell: which one
	Lines  string            `json:"lines,omitempty"`  // the shell for commands from the settings, when it is another one

	// Inside is the distro of WSL whose helper does the job, in place of
	// taskmux.exe: it starts Run there, in Dir, and then a shell.
	Inside string `json:"-"`
	Dir    string `json:"dir,omitempty"` // as the distro calls it
}

// Command is what the job starts, for people to read, or "".
func (j PaneJob) Command() string {
	switch {
	case j.Line != "":
		return j.Line
	case j.Show != "":
		return j.Show
	}
	return showCommand(j.Run)
}

// Args packs a job into one argument. Quotes and line breaks in it would not
// survive every shell on the way, and a file would have to be cleaned up.
func (j PaneJob) Args(exe string) ([]string, error) {
	b, err := json.Marshal(j)
	if err != nil {
		return nil, err
	}
	return []string{exe, "pane", base64.RawURLEncoding.EncodeToString(b)}, nil
}

// ArgsInside is Args for a job that the helper in a distro does. Nothing
// between here and the helper is a shell: the job is one argument, and the
// task in it reaches the agent as it was written.
func (j PaneJob) ArgsInside(helper, dir string) ([]string, error) {
	b, err := json.Marshal(PaneJob{Run: j.Run, Env: j.Env, Dir: dir})
	if err != nil {
		return nil, err
	}
	// The helper goes to the folder itself. wsl.exe starts the program
	// somewhere else when it cannot go where it was told.
	return []string{wsl.Exe(), "-d", j.Inside, "--cd", "~", "-e", helper, "pane", base64.RawURLEncoding.EncodeToString(b)}, nil
}

func RunPane(args []string) error {
	var j PaneJob
	if len(args) != 1 {
		return errors.New("pane is used by taskmux new")
	}
	b, err := base64.RawURLEncoding.DecodeString(args[0])
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	if err != nil {
		return errors.New("pane is used by taskmux new")
	}
	if j.Shell == "" {
		server, _, _ := psmux.OwnClient()
		j.Shell = defaultShell(context.Background(), server)
	}
	ctrlC := SurviveCtrlC()
	// The programs below get their environment from us, and are looked up in
	// it.
	env := j.Environment(os.Environ())
	os.Clearenv()
	for _, kv := range env {
		if name, value, _ := strings.Cut(kv, "="); name != "" {
			_ = os.Setenv(name, value)
		}
	}
	if len(j.Setup) > 0 {
		MarkSetup(j.Signal)
		j.setUp()
	}
	if j.Line != "" || len(j.Run) > 0 {
		j.start(ctrlC)
	}
	err = here(plainShell(j.Shell, j.Distro))
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return nil // the last command in the shell failed, which is not ours
	}
	return err
}

// here runs a command in this pane.
func here(cmd *exec.Cmd) error {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// Environment is what the programs in the pane get.
func (j PaneJob) Environment(from []string) []string {
	env := SessionEnv(from)
	if j.Venv != "" {
		scripts := filepath.Join(j.Venv, "Scripts")
		found := false
		for i, kv := range env {
			if name, value, _ := strings.Cut(kv, "="); strings.EqualFold(name, "PATH") {
				env[i], found = name+"="+scripts+string(filepath.ListSeparator)+value, true
			}
		}
		if !found {
			env = append(env, "PATH="+scripts)
		}
		env = append(env, "VIRTUAL_ENV="+j.Venv)
	}
	for k, v := range j.Env {
		env = append(env, k+"="+v)
	}
	if platform.ProgramName(j.Shell) == "wsl" {
		// A distro gets only the variables that this names, and with /p
		// its own name for a folder.
		list := "TASKMUX_MAIN/p:TASKMUX_ROOT/p:TASKMUX_BRANCH:TASKMUX_PORT"
		for _, kv := range from {
			if name, value, _ := strings.Cut(kv, "="); strings.EqualFold(name, "WSLENV") && value != "" {
				list = value + ":" + list
			}
		}
		env = append(env, "WSLENV="+list)
	}
	return env
}

func (j PaneJob) setUp() {
	done := j.runLines("setup", j.Setup, j.SetupIn)
	if done {
		fmt.Println("taskmux: setup is done")
	}
	if j.Signal != "" {
		SignalSetup(j.Signal, done)
	}
	if j.Rename {
		name := "shell"
		if !done {
			name = "setup failed"
		}
		renameOwnWindow(name)
	}
}

// runLines runs commands until one fails.
func (j PaneJob) runLines(what string, lines []string, dir string) bool {
	for i, line := range lines {
		fmt.Printf("taskmux: %s %d of %d: %s\n", what, i+1, len(lines), line)
		cmd := ShellCommandIn(cmp.Or(j.Lines, j.Shell), j.Distro, line)
		cmd.Dir = dir
		if err := here(cmd); err != nil {
			fmt.Printf("taskmux: this step failed (%v), so the rest was skipped\n", err)
			return false
		}
	}
	return true
}

// start runs the pane's program, when everything it needs has worked.
func (j PaneJob) start(ctrlC <-chan os.Signal) {
	not := func(why string) { fmt.Printf("taskmux: %s, so this was not started: %s\n", why, j.Command()) }
	if j.Wait != "" {
		fmt.Println("taskmux: waiting for setup; Ctrl+C to stop waiting")
		if why := WaitForSetup(j.Wait, ctrlC, 30*time.Second); why != "" {
			not(why)
			return
		}
	}
	if j.Venv != "" {
		if _, err := os.Stat(j.Venv); err != nil {
			not(j.Venv + " is not there")
			return
		}
	}
	if !j.runLines("step", j.Before, "") {
		not("a step failed")
		return
	}
	if j.Wait != "" || j.Venv != "" || len(j.Before) > 0 || j.Line != "" || j.Show != "" {
		fmt.Println("taskmux:", j.Command())
	}
	var cmd *exec.Cmd
	if j.Line != "" {
		cmd = ShellCommandIn(cmp.Or(j.Lines, j.Shell), j.Distro, j.Line)
	} else {
		file, err := FindProgram(j.Run[0], j.Venv)
		if err != nil {
			not(err.Error())
			return
		}
		cmd = exec.Command(file, j.Run[1:]...)
	}
	if err := here(cmd); err != nil && !StoppedByCtrlC(cmd) {
		fmt.Printf("taskmux: %s stopped: %v\n", platform.ProgramName(cmd.Path), err)
	}
}

// FindProgram looks in the Python environment first, then for the file
// itself, and then on PATH.
func FindProgram(file, venv string) (string, error) {
	name := filepath.Base(file)
	if venv != "" {
		if p, err := exec.LookPath(filepath.Join(venv, "Scripts", name)); err == nil {
			return p, nil
		}
	}
	if p, err := exec.LookPath(file); err == nil && !strings.Contains(strings.ToLower(p), `\program files\windowsapps\`) {
		return p, nil
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s was not found", name)
	}
	if filepath.IsAbs(file) {
		fmt.Printf("taskmux: %s is not there, using %s\n", file, p)
	}
	return p, nil
}

// Setup and the programs that need it run in different panes. An event of
// Windows tells how it ended; it is there as long as the setup pane is.
func setupEvent(id string, ok bool) *uint16 {
	name := `Local\taskmux-setup-failed-` + id
	if ok {
		name = `Local\taskmux-setup-done-` + id
	}
	p, _ := windows.UTF16PtrFromString(name)
	return p
}

func SignalSetup(id string, ok bool) {
	if h, err := windows.CreateEvent(nil, 1, 1, setupEvent(id, ok)); err != nil && h == 0 {
		fmt.Println("taskmux: could not tell the other panes:", err)
	}
	// The handle stays open, because the event goes away with the last one.
}

// MarkSetup says that setup is on its way, so that nobody waits for a pane
// that was closed.
func MarkSetup(id string) {
	p, _ := windows.UTF16PtrFromString(`Local\taskmux-setup-` + id)
	_, _ = windows.CreateEvent(nil, 1, 0, p)
}

// WaitForSetup returns why the program should not start, or "".
func WaitForSetup(id string, ctrlC <-chan os.Signal, patience time.Duration) string {
	there := func(name *uint16) bool {
		h, err := windows.OpenEvent(windows.SYNCHRONIZE, false, name)
		if err != nil {
			return false
		}
		_ = windows.CloseHandle(h)
		return true
	}
	mark, _ := windows.UTF16PtrFromString(`Local\taskmux-setup-` + id)
	alive, started := time.Now(), false
	for {
		switch {
		case there(setupEvent(id, true)):
			return ""
		case there(setupEvent(id, false)):
			return "setup failed"
		case there(mark):
			alive, started = time.Now(), true
		case started && time.Since(alive) > time.Second || time.Since(alive) > patience:
			return "the setup pane is gone"
		}
		select {
		case <-ctrlC:
			return "you stopped waiting"
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// plainShell is a shell for typing. psmux follows cd in PowerShell with a hook
// that it only adds to the shells it starts itself.
func plainShell(shell, distro string) *exec.Cmd {
	switch platform.ProgramName(shell) {
	case "wsl":
		if distro != "" {
			return exec.Command(shell, "-d", distro)
		}
	case "pwsh", "powershell":
		var hook strings.Builder
		for _, name := range []string{"Set-Location", "Push-Location", "Pop-Location"} {
			fmt.Fprintf(&hook, "function Global:%s { Microsoft.PowerShell.Management\\%s @args; try { [IO.Directory]::SetCurrentDirectory($PWD.ProviderPath) } catch {} }; ", name, name)
		}
		return exec.Command(shell, "-NoLogo", "-NoExit", "-Command", hook.String())
	}
	return exec.Command(shell)
}

// SurviveCtrlC leaves Ctrl+C to what runs in the pane. signal.Ignore does not
// work on Windows: the signal would end this process, and the pane with it.
func SurviveCtrlC() <-chan os.Signal {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	return c
}

func StoppedByCtrlC(cmd *exec.Cmd) bool {
	return cmd.ProcessState != nil && uint32(cmd.ProcessState.ExitCode()) == uint32(windows.STATUS_CONTROL_C_EXIT)
}

func renameOwnWindow(name string) {
	server, session, ok := psmux.OwnClient()
	if !ok {
		return
	}
	ctx := context.Background()
	panes, _ := psmux.ListPanes(ctx, server)
	for _, p := range panes {
		if p.Session == session && p.ID == os.Getenv("TMUX_PANE") {
			_, _ = psmux.Run(ctx, server, "rename-window", "-t", p.WindowTarget(), name)
		}
	}
}

// ShellCommand runs one line the way the shell would when you type it.
func ShellCommand(shell, line string) *exec.Cmd { return ShellCommandIn(shell, "", line) }

// ShellCommandIn is ShellCommand with the distro for wsl.exe as the shell, or
// "" for the default one.
func ShellCommandIn(shell, distro, line string) *exec.Cmd {
	switch platform.ProgramName(shell) {
	case "bash", "sh", "zsh":
		return exec.Command(shell, "-lc", line)
	case "cmd":
		cmd := exec.Command(shell)
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /d /s /c "` + line + `"`}
		return cmd
	case "pwsh", "powershell":
		return exec.Command(shell, "-NoLogo", "-Command", line)
	case "wsl":
		// It hands the rest of its command line to the shell of the distro
		// as it is, which is what typing the line there would do.
		cmd := exec.Command(shell)
		if wsl.ValidName(distro) {
			cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `wsl.exe -d ` + distro + ` --shell-type login -- ` + line}
		} else {
			cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `wsl.exe --shell-type login -- ` + line}
		}
		return cmd
	}
	return exec.Command(shell, "-c", line)
}

// defaultShell is the shell that psmux opens in a new pane.
func defaultShell(ctx context.Context, server string) string {
	out, _ := psmux.Run(ctx, server, "show-options", "-gv", "default-shell")
	for _, s := range []string{strings.TrimSpace(out), "pwsh", "powershell", "cmd"} {
		if s != "" {
			if p, err := exec.LookPath(s); err == nil {
				return p
			}
		}
	}
	return "cmd.exe"
}

// SessionEnv leaves out what belongs to the place taskmux was started from:
// the Python environment of another checkout, and the variables that Claude
// Code sets for programs it runs, which would make a new agent take itself for
// a part of that session. Ones that you set in Windows yourself are kept.
func SessionEnv(env []string) []string {
	var venv string
	claude := false
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "VIRTUAL_ENV":
			venv = value
		case "CLAUDECODE":
			claude = true
		}
	}
	var own map[string]string
	if claude {
		own = userEnv()
	}
	var out []string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if claude && setByClaude(upper) {
			mine, ok := own[upper]
			if !ok {
				continue
			}
			value = mine
		}
		if upper == NoWarm {
			continue
		}
		if venv != "" {
			switch upper {
			case "VIRTUAL_ENV", "VIRTUAL_ENV_PROMPT", "_OLD_VIRTUAL_PATH", "_OLD_VIRTUAL_PROMPT":
				continue
			case "PATH":
				value = pathWithout(value, venv)
			}
		}
		out = append(out, name+"="+value)
	}
	return out
}

func setByClaude(name string) bool {
	if name == "CLAUDE_CONFIG_DIR" {
		return false
	}
	for _, p := range []string{"CLAUDE_", "ANTHROPIC_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return name == "CLAUDECODE" || name == "AI_AGENT"
}

func pathWithout(list, dir string) string {
	var kept []string
	for _, p := range filepath.SplitList(list) {
		if !platform.InsideFolder(p, dir) {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, string(filepath.ListSeparator))
}

// userEnv is the environment that Windows gives to newly started programs.
func userEnv() map[string]string {
	all, err := windows.GetCurrentProcessToken().Environ(false)
	if err != nil {
		return nil
	}
	own := map[string]string{}
	for _, kv := range all {
		if name, value, ok := strings.Cut(kv, "="); ok {
			own[strings.ToUpper(name)] = value
		}
	}
	return own
}
