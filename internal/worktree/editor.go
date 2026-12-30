package worktree

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/wsl"
)

// EditorPlace is where an editor opens a checkout: in Windows, or in a distro
// of WSL.
type EditorPlace struct {
	Distro string // "" for Windows
	Dir    string // the checkout, as the distro calls it
}

func (p EditorPlace) String() string {
	if p.Distro == "" {
		return "Windows"
	}
	return p.Distro + " of WSL"
}

// PlaceEditor chooses the place for a checkout. It is a distro when the
// checkout is inside one, or when the agent runs in one that can reach the
// folder. mount is where the agent's distro shows the drives of Windows.
func PlaceEditor(cfg config.EditorConfig, tree *git.Checkout, agent, mount string) EditorPlace {
	if !cfg.InWSL() {
		return EditorPlace{}
	}
	if distro, dir, ok := wsl.FromShare(tree.Root); ok {
		if strings.EqualFold(distro, agent) {
			distro = agent // as WSL writes it
		}
		return EditorPlace{distro, dir}
	}
	if !wsl.ValidName(agent) {
		return EditorPlace{}
	}
	if dir := wsl.ToLinux(agent, mount, tree.Root); dir != "" {
		return EditorPlace{agent, dir}
	}
	return EditorPlace{}
}

func wslExe() string { return filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe") }

// findEditor is the full path of an editor of Windows.
func findEditor(e *config.Editor) (string, error) {
	p, err := exec.LookPath(e.Program)
	if err != nil {
		return "", fmt.Errorf("%s: %s was not found on PATH", e.Name, e.Program)
	}
	return p, nil
}

// findInDistro asks a distro whether it has the editor. A login shell
// answers, because that is what will start it. It starts a distro that is
// stopped, so it is only for what the user asked to open there.
func findInDistro(ctx context.Context, e *config.Editor, distro string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := platform.QuietCommand(ctx, wslExe(), "-d", distro, "--cd", "/", "--shell-type", "login", "--", "command", "-v", e.Program)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return fmt.Errorf("%s: %s was not found in %s of WSL", e.Name, e.Program, distro)
	}
	// wsl.exe failed itself. What it says about that goes to its output.
	if msg, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); platform.Clean(msg) != "" {
		return fmt.Errorf("%s: WSL: %s", e.Name, platform.Clean(msg))
	}
	return fmt.Errorf("%s: WSL: %s", e.Name, platform.CommandError(err))
}

// terminalEditor is the command line that opens a checkout in helix or vim,
// and the folder to start it in. An editor of a distro runs there, with the
// tools and the line endings of that side.
func terminalEditor(tree *git.Checkout, e *config.Editor, place EditorPlace, path string) (argv []string, dir string) {
	share := strings.HasPrefix(tree.Root, `\\`)
	switch {
	case place.Distro != "":
		argv = []string{wslExe(), "-d", place.Distro, "--cd", place.Dir, "--shell-type", "login", "--", e.Program}
		argv = append(argv, e.Args...)
	case share:
		// The editor gets the folder by name.
		argv = []string{path, tree.Root}
	default:
		argv = append([]string{path}, e.Args...)
	}
	if share {
		return argv, "" // psmux does not start a program in a network folder
	}
	return argv, tree.Root
}

// unsafeInPsmux is what makes psmux read a command as a line for a shell,
// which then does not run.
const unsafeInPsmux = "&%;$()|`<>\r\n"

// findTerminalEditor is terminalEditor for an editor that is there.
func findTerminalEditor(ctx context.Context, tree *git.Checkout, e *config.Editor, place EditorPlace) (argv []string, dir string, err error) {
	var path string
	if place.Distro != "" {
		err = findInDistro(ctx, e, place.Distro)
	} else {
		path, err = findEditor(e)
	}
	if err != nil {
		return nil, "", err
	}
	argv, dir = terminalEditor(tree, e, place, path)
	return argv, dir, nil
}

// EditorView opens a checkout in an editor in this terminal. The interface
// runs it in place of itself.
type EditorView struct {
	Tree   *git.Checkout
	Editor *config.Editor
	Place  EditorPlace
	In     io.Reader
	Out    io.Writer
	Errs   io.Writer
}

func (v *EditorView) SetStdin(r io.Reader)  { v.In = r }
func (v *EditorView) SetStdout(w io.Writer) { v.Out = w }
func (v *EditorView) SetStderr(w io.Writer) { v.Errs = w }

func (v *EditorView) Run() error {
	argv, dir, err := findTerminalEditor(context.Background(), v.Tree, v.Editor, v.Place)
	if err != nil {
		return err
	}
	defer platform.KeepInput(v.In)()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = v.In, v.Out, v.Errs
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", v.Editor.Name, err)
	}
	return nil
}

// codeLauncher matches the line of VS Code's code.cmd that starts it:
// "%~dp0..\Code.exe" "%~dp0..\resources\app\out\cli.js" %*
// Newer versions have a folder for the version before resources.
var codeLauncher = regexp.MustCompile(`(?i)"%~dp0([^"\r\n]+\.exe)"\s+"%~dp0([^"\r\n]+\.js)"\s+%\*`)

// codeProgram looks through the .cmd file that starts VS Code, for its
// Code.exe and the script that reads the command line. ok is false when it
// is another kind of file.
func codeProgram(path string) (argv []string, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	m := codeLauncher.FindSubmatch(b)
	if m == nil {
		return nil, false
	}
	dir := filepath.Dir(path)
	exe, cli := filepath.Join(dir, string(m[1])), filepath.Join(dir, string(m[2]))
	for _, f := range []string{exe, cli} {
		if st, err := os.Stat(f); err != nil || st.IsDir() {
			return nil, false
		}
	}
	return []string{exe, cli}, true
}

// WSLExtension is the extension that lets VS Code work in a distro.
const WSLExtension = "ms-vscode-remote.remote-wsl"

// RemoteURI names a folder of a distro for VS Code.
func RemoteURI(place EditorPlace) string {
	parts := strings.Split(strings.Trim(place.Dir, "/"), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "vscode-remote://wsl+" + url.PathEscape(place.Distro) + "/" + strings.Join(parts, "/")
}

// lacksWSLExtension tells whether VS Code is known to be without the
// extension. When its folder of extensions cannot be read, VS Code is left to
// say so itself.
func lacksWSLExtension(dir string) bool {
	list, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range list {
		if strings.HasPrefix(strings.ToLower(e.Name()), WSLExtension+"-") {
			return false
		}
	}
	return true
}

func extensionsDir() string {
	if dir := os.Getenv("VSCODE_EXTENSIONS"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".vscode", "extensions")
}

// unsafeInCmd is what cmd.exe would read as something else than text.
const unsafeInCmd = "&%^!\"<>|()\r\n"

// codeCommand is the command line that opens a checkout in a new window of VS
// Code, and the folder to start it in. path is what "code" is on PATH. node
// is true when Code.exe has to be told to run a script.
//
// Code.exe is started itself where that can be done. The .cmd file runs under
// cmd.exe, where a folder name with & or % in it does not survive, and which
// cannot have a folder of a distro as its current one: it goes to C:\Windows
// and VS Code opens that.
func codeCommand(tree *git.Checkout, e *config.Editor, place EditorPlace, path string) (argv []string, dir string, node bool, err error) {
	what := []string{tree.Root}
	if place.Distro != "" {
		what = []string{"--folder-uri", RemoteURI(place)}
	}
	if strings.EqualFold(filepath.Ext(path), ".exe") {
		return slices.Concat([]string{path, "-n"}, what), "", false, nil
	}
	if direct, ok := codeProgram(path); ok {
		return slices.Concat(direct, []string{"-n"}, what), "", true, nil
	}
	_, _, share := wsl.FromShare(tree.Root)
	switch {
	case place.Distro == "" && !share && !strings.HasPrefix(tree.Root, `\\`):
		// It gets the folder as its current one, so the name does not go
		// through the .cmd file.
		return append([]string{path}, e.Args...), tree.Root, false, nil
	case strings.ContainsAny(what[len(what)-1], unsafeInCmd):
		return nil, "", false, fmt.Errorf("%s: %s is not the code.cmd of VS Code, and the folder's name would not survive it", e.Name, path)
	}
	return slices.Concat([]string{path, "-n"}, what), "", false, nil
}

// codeEnv is what VS Code is started with: without the variables of psmux and
// Claude Code, and as code.cmd sets them.
func codeEnv(env []string, node bool) []string {
	if !node {
		return env
	}
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, "VSCODE_DEV") || strings.EqualFold(name, "ELECTRON_RUN_AS_NODE")
	})
	return append(env, "ELECTRON_RUN_AS_NODE=1")
}

// OpenOwnWindow starts an editor that has a window of its own.
func OpenOwnWindow(ctx context.Context, tree *git.Checkout, e *config.Editor, place EditorPlace) error {
	path, err := findEditor(e)
	if err != nil {
		return err
	}
	if place.Distro != "" && lacksWSLExtension(extensionsDir()) {
		return fmt.Errorf(`%s: install the WSL extension of VS Code (%s) to open a folder in %s, or put "wsl": "never" under "editor" in the settings`, e.Name, WSLExtension, place)
	}
	argv, dir, node, err := codeCommand(tree, e, place, path)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := platform.QuietCommand(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = codeEnv(SessionEnv(psmux.Env()), node)
	// The editor's window can keep our pipe open after its starter has ended.
	// That is not a failure.
	if _, err := cmd.Output(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("%s: %s", e.Name, platform.CommandError(err))
	}
	return nil
}

// OpenEditorWindow opens a checkout in a new window of the psmux session that
// beside is in, or finds the window where that editor has it open already.
// distros is what the distros of WSL last said about their programs.
func OpenEditorWindow(ctx context.Context, tree *git.Checkout, e *config.Editor, place EditorPlace, beside *psmux.Pane, distros map[string]*wsl.Snapshot) (*psmux.Pane, error) {
	var err error
	if beside, err = psmux.CurrentPane(ctx, beside); err != nil {
		return nil, err
	}
	in := SessionRef{beside.Server, beside.Session}
	panes, err := in.panes(ctx)
	if err != nil {
		return nil, err
	}
	if p := editorPane(panes, programsIn(panes), tree, e); p != nil {
		return p, nil
	}
	if p := editorPaneInWSL(panes, distros, tree, e); p != nil {
		return p, nil
	}
	argv, dir, err := findTerminalEditor(ctx, tree, e, place)
	if err != nil {
		return nil, err
	}
	for _, a := range argv {
		if i := strings.IndexAny(a, unsafeInPsmux); i >= 0 {
			return nil, fmt.Errorf(`%s: psmux cannot start a program with %q on its command line, which the folder's name has; "open": "inline" works here`, e.Name, a[i:i+1])
		}
	}
	args := []string{"new-window", "-d", "-t", in.Name + ":", "-n", e.Name}
	if dir != "" {
		args = append(args, "-c", dir)
	}
	if _, err := psmux.Run(ctx, in.Server, append(append(args, "--"), argv...)...); err != nil {
		return nil, err
	}
	for range 30 {
		now, err := in.panes(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range now {
			if !slices.ContainsFunc(panes, func(old *psmux.Pane) bool { return old.ID == p.ID }) {
				return p, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New(e.Name + " closed at once, or psmux did not open a window for it")
}

func (r SessionRef) panes(ctx context.Context) ([]*psmux.Pane, error) {
	all, err := psmux.ListPanes(ctx, r.Server)
	return slices.DeleteFunc(all, func(p *psmux.Pane) bool { return !r.has(p) }), err
}

// editorPane is the pane where somebody has the checkout open in the editor.
func editorPane(panes []*psmux.Pane, programs map[*psmux.Pane][]Program, tree *git.Checkout, e *config.Editor) *psmux.Pane {
	for _, p := range panes {
		if q := Foreground(programs[p]); q == nil || q.name() != e.Program {
			continue
		}
		// A worktree can be inside the main checkout, so the folder alone
		// does not tell.
		if at := git.Find(p.Path); at != nil && platform.SameFolder(at.Root, tree.Root) {
			return p
		}
	}
	return nil
}

// editorPaneInWSL is the pane where the editor of a distro has the checkout
// open. Windows does not see that editor: the distros tell about it.
func editorPaneInWSL(panes []*psmux.Pane, distros map[string]*wsl.Snapshot, tree *git.Checkout, e *config.Editor) *psmux.Pane {
	for _, distro := range slices.Sorted(maps.Keys(distros)) {
		look := distros[distro]
		root := wsl.ToLinux(distro, look.Mount, tree.Root)
		if root == "" {
			continue
		}
		for _, q := range look.Procs {
			if q.Pane == nil || q.Pane.ID == "" || platform.ProgramName(q.Name) != e.Program {
				continue
			}
			if q.Cwd != root && !strings.HasPrefix(q.Cwd, strings.TrimSuffix(root, "/")+"/") {
				continue
			}
			i := slices.IndexFunc(panes, func(p *psmux.Pane) bool {
				return p.Server == q.Pane.Server && p.Session == q.Pane.Session && p.ID == q.Pane.ID
			})
			if i < 0 {
				continue
			}
			// A worktree can be inside the main checkout here too.
			if at := git.Find(wsl.ToWindows(distro, look.Mount, q.Cwd)); at != nil && wsl.ToLinux(distro, look.Mount, at.Root) == root {
				return panes[i]
			}
		}
	}
	return nil
}

// openEditor is an editor that a psmux session would take with it, with text
// that may not have been saved.
type openEditor struct {
	name string
	pane *psmux.Pane
}

func (o openEditor) String() string { return o.name + " is open in the psmux pane " + o.pane.Target() }

// openEditors finds the editors in some panes. One that another program has
// started, as git does for a message, counts too.
func openEditors(panes []*psmux.Pane, programs map[*psmux.Pane][]Program) []openEditor {
	var open []openEditor
	for _, p := range panes {
		for _, q := range programs[p] {
			i := slices.IndexFunc(config.Editors, func(e config.Editor) bool { return e.Terminal && e.Program == q.name() })
			if i >= 0 {
				open = append(open, openEditor{config.Editors[i].Name, p})
				break
			}
		}
	}
	return open
}
