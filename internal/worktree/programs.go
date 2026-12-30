package worktree

import (
	"hash/fnv"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/wsl"
)

// Program is a process in a pane.
type Program struct {
	Path string // of the .exe
	Argv []string
	PID  uint32
}

// programsIn lists what runs in each pane, oldest first.
func programsIn(panes []*psmux.Pane) map[*psmux.Pane][]Program {
	table, err := platform.Processes()
	if err != nil {
		return nil
	}
	type started struct {
		pid uint32
		at  int64
	}
	byHost, found := discover.PanesByConsole(panes), map[*psmux.Pane][]started{}
	for pid := range table {
		if p := byHost[platform.ConsoleHost(pid)]; p != nil {
			if at, ok := platform.ProcessStart(pid); ok {
				found[p] = append(found[p], started{pid, at})
			}
		}
	}
	out := map[*psmux.Pane][]Program{}
	for p, list := range found {
		sort.Slice(list, func(i, j int) bool { return list[i].at < list[j].at })
		for _, s := range list {
			argv, err := platform.CommandLine(s.pid)
			if err == nil && len(argv) > 0 && !platform.IsUs(s.pid, argv) {
				out[p] = append(out[p], Program{platform.ImagePath(s.pid), argv, s.pid})
			}
		}
	}
	return out
}

var unixShells = map[string]bool{"bash": true, "sh": true, "zsh": true, "fish": true, "dash": true}

// wsl.exe counts as one: what runs in it are programs of Linux, which only
// the distro knows.
func isShell(name string) bool {
	return unixShells[name] || name == "pwsh" || name == "powershell" || name == "cmd" || name == "nu" || name == "wsl"
}

// DistroIn is the distro of WSL that a pane's shell was asked to open, or "".
func DistroIn(list []Program) string {
	for _, p := range list {
		if p.name() == "wsl" && p.shellScript() == 0 {
			return wsl.DistroIn(p.Argv)
		}
	}
	return ""
}

func (p Program) name() string {
	if p.Path != "" {
		return platform.ProgramName(p.Path)
	}
	return platform.ProgramName(p.Argv[0])
}

// file is the program to start. Programs from the Windows store cannot be
// started by the path they run from, but the one they were called by works.
func (p Program) file() string {
	if filepath.IsAbs(p.Argv[0]) || p.Path == "" {
		return p.Argv[0]
	}
	return p.Path
}

// shellScript is the place of the script in a shell's arguments, or 0 when
// the shell runs commands that somebody types.
func (p Program) shellScript() int {
	name := p.name()
	for i := 1; i < len(p.Argv); i++ {
		a := p.Argv[i]
		switch {
		case unixShells[name]:
			if a == "-o" || a == "-O" || a == "--rcfile" || a == "--init-file" {
				i++
			} else if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
				return 0
			} else if !strings.HasPrefix(a, "-") {
				return i
			}
		case name == "pwsh" || name == "powershell":
			if strings.EqualFold(a, "-file") || strings.EqualFold(a, "-f") {
				return min(i+1, len(p.Argv)-1)
			}
			if strings.HasPrefix(strings.ToLower(a), "-c") {
				return 0
			}
		default:
			return 0
		}
	}
	return 0
}

// Foreground is the program that somebody started in a pane: the first one
// that is not a shell waiting for commands. Later ones were started by it.
func Foreground(list []Program) *Program {
	for i, p := range list {
		if !isShell(p.name()) || p.shellScript() > 0 {
			return &list[i]
		}
	}
	return nil
}

// ShellIn is the shell of a pane, or "".
func ShellIn(list []Program) string {
	for _, p := range list {
		if isShell(p.name()) && p.shellScript() == 0 {
			return p.file()
		}
	}
	return ""
}

// StartedIn is the folder a pane's program was started in, when psmux does not
// know it, or "". py, the launcher of Python, goes to C:\Windows itself, but
// starts Python in the right folder.
func StartedIn(list []Program) string {
	p := Foreground(list)
	if p == nil || p.name() != "py" {
		return ""
	}
	after := false
	for _, q := range list {
		if after && strings.HasPrefix(q.name(), "python") {
			return platform.ProcessFolder(q.PID)
		}
		after = after || q.PID == p.PID
	}
	return ""
}

// view is one way to name what a process runs. "node ...\npm-cli.js run dev"
// is also "npm run dev".
type view struct {
	program string
	args    []string
}

func (p Program) views() []view {
	name, args := p.name(), p.Argv[1:]
	views := []view{{name, args}}
	script := -1
	switch {
	case isShell(name):
		script = p.shellScript() - 1
	case names.IsInterpreter(name) || name == "py":
		if name == "py" {
			args = withoutVersion(args)
		}
		if name == "py" || strings.HasPrefix(name, "python") && name != "python" {
			views = append(views, view{"python", args})
		}
		for i := 0; i < len(args) && script < 0; i++ {
			switch a := args[i]; {
			case a == "-m" && i+1 < len(args) && name != "node":
				return append(views, view{strings.ToLower(args[i+1]), args[i+2:]})
			case a == "-c" || a == "-e" || a == "--eval" || a == "-p":
				return views
			case a == "-r", a == "--require", a == "--import", a == "--loader", a == "--experimental-loader", a == "-C", a == "--conditions", a == "-X", a == "-W":
				i++ // has a value
			case strings.HasPrefix(a, "-"):
			default:
				script = i
			}
		}
	}
	if script < 0 {
		return views
	}
	base := platform.ProgramName(args[script])
	switch ext := filepath.Ext(base); ext {
	case ".js", ".cjs", ".mjs", ".ts", ".py", ".sh", ".ps1":
		base = strings.TrimSuffix(base, ext)
	}
	base = strings.TrimSuffix(base, "-cli") // npm-cli.js and npx-cli.js
	return append(views, view{base, args[script+1:]})
}

var pyVersion = regexp.MustCompile(`^-(\d[\d.]*(-\d+)?|V:.+)$`)

// withoutVersion drops what only py, the launcher of Python on Windows,
// understands: which Python to run.
func withoutVersion(args []string) []string {
	if len(args) > 0 && pyVersion.MatchString(args[0]) {
		return args[1:]
	}
	return args
}

// inVenv makes a command use the Python of its environment. That is only ever
// called python.exe there, and py can run another one.
func inVenv(argv []string) []string {
	switch name := platform.ProgramName(argv[0]); {
	case name == "py":
		return append([]string{"python.exe"}, withoutVersion(argv[1:])...)
	case strings.HasPrefix(name, "python") && name != "python" && name != "pythonw":
		return append([]string{"python.exe"}, argv[1:]...)
	}
	return argv
}

// Short is the shortest way to say what runs.
func (p Program) Short() string {
	v := p.views()
	last := v[len(v)-1]
	return showCommand(append([]string{last.program}, last.args...))
}

// matches returns the view that a rule is about, or nil.
func RuleMatches(r config.ProgramRule, p Program) *view {
	want := platform.ProgramName(r.Program)
	if want == "py" {
		want = "python" // the same thing, typed in another way
	}
	for _, v := range p.views() {
		if v.program == want && (r.Args == "" || config.GlobMatch(r.Args, strings.Join(v.args, " "))) {
			return &v
		}
	}
	return nil
}

func FindRule(rules []config.ProgramRule, p Program) (*config.ProgramRule, *view) {
	for i, r := range rules {
		if v := RuleMatches(r, p); v != nil {
			return &rules[i], v
		}
	}
	return nil, nil
}

// Values are what the placeholders in the settings stand for.
type Values struct {
	Main, Root, Branch string
	Port               int
}

func (v Values) expand(s string) string {
	s = strings.NewReplacer(
		"{root}", filepath.ToSlash(v.Root), "{main}", filepath.ToSlash(v.Main),
		"{branch}", v.Branch, "{port}", strconv.Itoa(v.Port)).Replace(s)
	return config.AnyPlaceholder.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.Atoi(config.AnyPlaceholder.FindStringSubmatch(m)[1])
		return strconv.Itoa(v.Port + n)
	})
}

func (v Values) expandAll(list []string) []string {
	var out []string
	for _, s := range list {
		out = append(out, v.expand(s))
	}
	return out
}

// apply is the job that starts a program again the way its rule says.
func ApplyRule(r config.ProgramRule, p Program, seen *view, v Values, shell string) PaneJob {
	j := PaneJob{Before: v.expandAll(r.Before), Env: map[string]string{}}
	for k, s := range r.Env {
		j.Env[k] = v.expand(s)
	}
	if r.Venv != "" {
		j.Venv = filepath.FromSlash(v.expand(r.Venv))
		if !filepath.IsAbs(j.Venv) {
			j.Venv = filepath.Join(v.Root, j.Venv)
		}
	}
	if r.Run != "" {
		j.Line = v.expand(r.Run)
		return j
	}
	argv := append([]string{p.file()}, p.Argv[1:]...)
	if r.Venv != "" {
		argv = inVenv(argv)
	}
	for i := range argv {
		argv[i] = MovePaths(argv[i], v.Main, v.Root)
	}
	for _, name := range r.RemoveArgs {
		argv = RemoveArg(argv, name)
	}
	names := make([]string, 0, len(r.SetArgs))
	for name := range r.SetArgs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		argv = SetArg(argv, name, v.expand(r.SetArgs[name]), seen.program == "npm")
	}
	if i := p.shellScript(); i > 0 && unixShells[p.name()] {
		// Started on its own, Git's shell does not find its other programs.
		// One started by the pane's shell does.
		if !unixShells[platform.ProgramName(shell)] {
			shell = "bash"
			if git := gitBash(p.Path); git != "" {
				shell = git
			}
		}
		argv[0] = p.name()
		var quoted []string
		for _, a := range argv {
			quoted = append(quoted, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
		}
		j.Run = []string{shell, "-lc", "exec " + strings.Join(quoted, " ")}
		j.Show = showCommand(argv)
		return j
	}
	j.Run = argv
	return j
}

// gitBash is the bash.exe that sets up Git's programs, for a shell that
// belongs to the same Git. Other installs with a usr\bin, such as MSYS2, do
// not have one.
func gitBash(path string) string {
	dir, ok := strings.CutSuffix(strings.ToLower(filepath.Dir(path)), `\usr\bin`)
	if !ok {
		return ""
	}
	if bash := filepath.Join(path[:len(dir)], "bin", "bash.exe"); isFile(bash) {
		return bash
	}
	return ""
}

// isFile can be replaced in tests, which have no Git in a fixed place.
var isFile = func(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// MovePaths turns paths in the main checkout into the same ones in the
// worktree, in the way each was written: C:\x, C:/x or /c/x.
func MovePaths(s, main, root string) string {
	unix := func(p string) string {
		if len(p) < 2 || p[1] != ':' {
			return ""
		}
		return "/" + strings.ToLower(p[:1]) + filepath.ToSlash(p[2:])
	}
	for _, f := range [][2]string{{main, root}, {filepath.ToSlash(main), filepath.ToSlash(root)}, {unix(main), unix(root)}} {
		from, to := strings.TrimRight(f[0], `\/`), f[1]
		if from == "" {
			continue
		}
		var out strings.Builder
		for at := 0; at < len(s); {
			if len(s)-at >= len(from) && strings.EqualFold(s[at:at+len(from)], from) && pathStarts(s[:at]) && pathEnds(s[at+len(from):]) {
				out.WriteString(to)
				at += len(from)
				continue
			}
			out.WriteByte(s[at])
			at++
		}
		s = out.String()
	}
	return s
}

// pathStarts tells whether a path can begin after this text.
func pathStarts(before string) bool {
	if before == "" {
		return true
	}
	c := before[len(before)-1]
	return strings.IndexByte(`=:;,'"( @`, c) >= 0 || strings.HasSuffix(before, "//") || strings.HasSuffix(before, "file:///")
}

// pathEnds tells whether a folder's name is complete before this text.
func pathEnds(after string) bool {
	return after == "" || strings.IndexByte(`\/:;,'") `, after[0]) >= 0
}

// RemoveArg drops an option, written as --x or --x=value. "--x *" also drops
// the argument after it.
func RemoveArg(argv []string, name string) []string {
	name, value := strings.CutSuffix(name, " *")
	out := argv[:1:1]
	for i := 1; i < len(argv); i++ {
		switch {
		case argv[i] == name:
			if value {
				i++
			}
		case strings.HasPrefix(argv[i], name+"="):
		default:
			out = append(out, argv[i])
		}
	}
	return out
}

// SetArg gives an option a value, or adds the option. An empty value is for
// options that have none.
func SetArg(argv []string, name, value string, npm bool) []string {
	argv = slices.Clone(argv)
	for i := 1; i < len(argv); i++ {
		if strings.HasPrefix(argv[i], name+"=") {
			argv[i] = name
			if value != "" {
				argv[i] += "=" + value
			}
			return argv
		}
		if argv[i] == name {
			if value == "" {
				return argv
			}
			if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				argv[i+1] = value
				return argv
			}
			return slices.Insert(argv, i+1, value)
		}
	}
	if npm && !names.Contains(argv, "--") {
		argv = append(argv, "--") // what follows is for the script, not for npm
	}
	argv = append(argv, name)
	if value != "" {
		argv = append(argv, value)
	}
	return argv
}

// Every worktree gets a few ports of its own, below the ones that Windows
// hands out by itself.
const (
	FirstPort = 20000
	LastPort  = 30000
)

// pickPort finds ports that nothing uses, and no other worktree of the repo.
// Repos start at different ones, because their servers may not run now.
func pickPort(repo string, taken map[int]bool, free func(first int) bool) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(repo)))
	groups := (LastPort - FirstPort) / config.PortsEach
	start := int(h.Sum32() % uint32(groups))
	for i := range groups {
		port := FirstPort + (start+i)%groups*config.PortsEach
		if !taken[port] && free(port) {
			return port
		}
	}
	return FirstPort + start*config.PortsEach
}

func portsFree(first int) bool {
	var mu sync.Mutex
	var wg sync.WaitGroup
	free := true
	for n := range config.PortsEach {
		wg.Go(func() {
			at := net.JoinHostPort("127.0.0.1", strconv.Itoa(first+n))
			used := false
			if c, err := net.DialTimeout("tcp", at, 100*time.Millisecond); err == nil {
				c.Close()
				used = true
			} else if l, err := net.Listen("tcp", at); err != nil { // Windows keeps some for itself
				used = true
			} else {
				l.Close()
			}
			// A server for localhost can listen on IPv6 only.
			if c, err := net.DialTimeout("tcp", net.JoinHostPort("::1", strconv.Itoa(first+n)), 100*time.Millisecond); err == nil {
				c.Close()
				used = true
			}
			mu.Lock()
			free = free && !used
			mu.Unlock()
		})
	}
	wg.Wait()
	return free
}
