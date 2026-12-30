// Package connect installs the hooks and plugins of each agent.
package connect

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/tailscale/hujson"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
)

//go:embed plugins/reporter.js
var pluginReporter string

//go:embed plugins/opencode.js
var OpencodePlugin string

// OpencodeEntry is relative to tui.json, so it survives moving the folder.
const OpencodeEntry = "./plugins/taskmux/tui.js"

// Connection is something that `taskmux setup` can connect.
type Connection struct {
	Name    string
	Program string // what to look for on PATH; empty for psmux itself
	setup   func(remove bool) (Plan, error)
	Status  func() string // starts with "connected" when it is
}

var Connections = connectionsOn(runtime.GOOS)

func connectionsOn(system string) []Connection {
	list := []Connection{
		{"opencode", names.ConnectPrograms["opencode"], opencodeSetup, opencodeStatus},
		{"codex", names.ConnectPrograms["codex"], codexSetup, codexStatus},
		{"antigravity", names.ConnectPrograms["antigravity"], antigravitySetup, antigravityStatus},
		{"copilot", names.ConnectPrograms["copilot"], copilotSetup, copilotStatus},
		{"cursor", names.ConnectPrograms["cursor"], cursorSetup, cursorStatus},
		{"gemini", names.ConnectPrograms["gemini"], geminiSetup, geminiStatus},
		{"pi", names.ConnectPrograms["pi"], piSetup, piStatus},
	}
	if system == "windows" {
		// psmux is a program of Windows, so a distro of WSL has no keys to add.
		list = append(list, Connection{"psmux", "", PsmuxSetup, PsmuxStatus})
	}
	return list
}

func ConnectionOf(name string) *Connection {
	for i := range Connections {
		if Connections[i].Name == name {
			return &Connections[i]
		}
	}
	return nil
}

var stdin = bufio.NewReader(os.Stdin)

// Confirm asks a question; anything but yes is no.
func Confirm(question string) bool {
	defer platform.LineInput(os.Stdin)()
	fmt.Print(question + " [y/N] ")
	answer, err := stdin.ReadString('\n')
	if err != nil {
		fmt.Println()
	}
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

// On Windows these reach the distros of WSL. The helper in a distro has
// neither.
var (
	setupInDistro func(distro string, args []string) error
	showDistros   func()
)

// safeWord is an agent's name that a shell reads as one plain word.
var safeWord = regexp.MustCompile(`^[a-z0-9-]*$`)

func RunSetup(args []string) error {
	fs := platform.NewFlags()
	remove := fs.Bool("remove", false, "")
	yes := fs.Bool("yes", false, "")
	distro := fs.String("wsl", "", "")
	asJSON := fs.Bool("json", false, "") // what doctor asks the helper in a distro
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Allow options after the agent's name too.
	agent := fs.Arg(0)
	if fs.NArg() > 1 {
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return err
		}
		if fs.NArg() > 0 {
			return fmt.Errorf("unexpected argument %q", fs.Arg(0))
		}
	}
	if *distro != "" {
		if setupInDistro == nil {
			return errors.New("--wsl is for taskmux on Windows; here, setup is for this distro")
		}
		if !safeWord.MatchString(agent) {
			return fmt.Errorf("cannot connect %q", agent)
		}
		var pass []string
		if *remove {
			pass = append(pass, "--remove")
		}
		if *yes {
			pass = append(pass, "--yes")
		}
		if agent != "" {
			pass = append(pass, agent)
		}
		return setupInDistro(*distro, pass)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		return enc.Encode(HostStatus{Helper: helperBuild(), Agents: Statuses()})
	}
	if agent == "" {
		fmt.Printf("%-12s%s\n", "claude", "always connected")
		for _, c := range Connections {
			fmt.Printf("%-12s%s\n", c.Name, c.Status())
		}
		if showDistros != nil {
			showDistros()
		}
		return nil
	}
	if agent == "claude" {
		fmt.Println("Claude Code needs no setup.")
		return nil
	}
	c := ConnectionOf(agent)
	if c == nil {
		var names []string
		for _, c := range Connections {
			names = append(names, c.Name)
		}
		return fmt.Errorf("cannot connect %q; only %s", agent, strings.Join(names, ", "))
	}
	p, err := c.setup(*remove)
	if err != nil {
		return err
	}
	if len(p.Steps) == 0 {
		fmt.Println("Nothing to change.")
		return nil
	}
	fmt.Println("This will:")
	for _, s := range p.Steps {
		fmt.Println("  -", s.Text)
	}
	if !*yes {
		if !Confirm("Go ahead?") {
			return errors.New("nothing was changed")
		}
	}
	for _, s := range p.Steps {
		if err := s.Do(); err != nil {
			return fmt.Errorf("%s: %w", s.Text, err)
		}
	}
	fmt.Println("Done.", p.after)
	return nil
}

type step struct {
	Text string
	Do   func() error
}

type Plan struct {
	Steps []step
	after string // what is left for the user to do
}

func (p *Plan) add(text string, do func() error) { p.Steps = append(p.Steps, step{text, do}) }

func opencodeSetup(remove bool) (Plan, error) {
	dir, err := opencodeDir()
	if err != nil {
		return Plan{}, err
	}
	if remove {
		return PlanOpencodeRemove(dir)
	}
	v, err := programVersion("opencode", "the opencode terminal program is not on PATH (sessions in the OpenCode desktop app cannot be connected)")
	if err != nil {
		return Plan{}, err
	}
	if v[0] < 1 || v[0] > 2 {
		return Plan{}, fmt.Errorf("OpenCode %d.%d.%d is not supported, only versions 1 and 2", v[0], v[1], v[2])
	}
	return PlanOpencode(dir, v[0])
}

func opencodeDir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "opencode"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config", "opencode"), err
}

var VersionNumber = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func programVersion(name, missing string) (v [3]int, err error) {
	bin, err := findProgram(name)
	if err != nil {
		return v, errors.New(missing)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := platform.QuietCommand(ctx, bin, "--version")
	cmd.Env = programEnv(bin)
	out, err := cmd.Output()
	if err != nil {
		return v, fmt.Errorf("%s --version: %s", name, platform.CommandError(err))
	}
	m := VersionNumber.FindSubmatch(out)
	if m == nil {
		return v, fmt.Errorf("%s --version printed %q", name, platform.Clean(string(out)))
	}
	for i := range v {
		if v[i], err = strconv.Atoi(string(m[i+1])); err != nil {
			return v, err
		}
	}
	return v, nil
}

func opencodeStatus() string {
	dir, err := opencodeDir()
	if err != nil {
		return err.Error()
	}
	return FileStatus("opencode", filepath.Join(dir, "plugins", "taskmux", "tui.js"), func(exe string) string { return PluginFor(OpencodePlugin, exe) })
}

// setupRecord remembers a config file as it was, so that remove can put back
// exactly that.
type setupRecord struct {
	Path     string `json:"path"`
	Existed  bool   `json:"existed"`
	Original []byte `json:"original"`
	Written  []byte `json:"written"`
}

func setupRecordPath(agent string) (string, error) {
	d, err := platform.LocalDir()
	return filepath.Join(d, "setup", agent+".json"), err
}

func loadSetupRecord(agent string) (setupRecord, error) {
	var rec setupRecord
	path, err := setupRecordPath(agent)
	if err != nil {
		return rec, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return rec, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &rec)
	}
	if err != nil {
		return rec, fmt.Errorf("%s: %w", path, err)
	}
	return rec, nil
}

func saveSetupRecord(agent string, rec setupRecord) error {
	path, err := setupRecordPath(agent)
	if err != nil {
		return err
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return platform.WriteFile(path, b)
}

// configEdit is a change to one of an agent's config files. add and remove
// return the new contents, and whether anything changed.
type configEdit struct {
	agent, path string
	what        string // what is added, for the user
	add, remove func([]byte) ([]byte, bool, error)
}

// byteOrderMark is what some Windows editors put at the start of a file. The
// parsers do not take it.
var byteOrderMark = []byte("\xef\xbb\xbf")

// keepingMark makes add and remove work on a file that starts with a byte
// order mark, and leaves the mark where it was.
func (e configEdit) keepingMark() configEdit {
	wrap := func(f func([]byte) ([]byte, bool, error)) func([]byte) ([]byte, bool, error) {
		return func(src []byte) ([]byte, bool, error) {
			body, marked := bytes.CutPrefix(src, byteOrderMark)
			out, changed, err := f(body)
			if err != nil || !marked {
				return out, changed, err
			}
			return append(bytes.Clone(byteOrderMark), out...), changed, nil
		}
	}
	e.add, e.remove = wrap(e.add), wrap(e.remove)
	return e
}

// leavesNothing tells whether a file from which ours was taken out holds only
// what setup itself would have put around it, such as an empty "hooks".
func (e configEdit) leavesNothing(out []byte) bool {
	made, _, err := e.add(nil)
	if err != nil {
		return false
	}
	bare, _, err := e.remove(made)
	if err != nil {
		return false
	}
	out = bytes.TrimSpace(bytes.TrimPrefix(out, byteOrderMark))
	if bare = bytes.TrimSpace(bare); len(out) == 0 || len(bare) == 0 {
		return len(out) == len(bare)
	}
	return sameJSON(out, bare)
}

func (p *Plan) edit(e configEdit) error {
	e = e.keepingMark()
	now, err := os.ReadFile(e.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	rec := setupRecord{Path: e.path, Existed: err == nil}
	old, err := loadSetupRecord(e.agent)
	if err != nil {
		return err
	}
	clean, ours := now, false
	if rec.Existed {
		if clean, ours, err = e.remove(now); err != nil {
			return fmt.Errorf("%s: %w", e.path, err)
		}
	}
	rec.Original = now
	if ours {
		// Set up before: what to put back is the file without our entries.
		rec.Original = clean
		if old.Path == e.path && bytes.Equal(old.Written, now) {
			rec.Original, rec.Existed = old.Original, old.Existed
		}
	}
	written, changed, err := e.add(now)
	if err != nil {
		return fmt.Errorf("%s: %w", e.path, err)
	}
	if !changed {
		return nil
	}
	rec.Written = written
	verb := "create " + e.path + " with "
	if now != nil {
		verb = "add to " + e.path + ": "
	}
	p.add(verb+e.what, func() error {
		if err := os.MkdirAll(filepath.Dir(e.path), 0o755); err != nil {
			return err
		}
		if err := saveSetupRecord(e.agent, rec); err != nil {
			return err
		}
		return platform.WriteFile(e.path, rec.Written)
	})
	return nil
}

func (p *Plan) undo(e configEdit) error {
	e = e.keepingMark()
	rec, err := loadSetupRecord(e.agent)
	if err != nil {
		return err
	}
	if rec.Path != "" {
		e.path = rec.Path
	}
	now, err := os.ReadFile(e.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if rec.Written != nil && bytes.Equal(now, rec.Written) {
		if rec.Existed {
			p.add("put "+e.path+" back as it was", func() error { return platform.WriteFile(e.path, rec.Original) })
		} else {
			p.add("delete "+e.path+", which setup created", func() error { return os.Remove(e.path) })
		}
		return nil
	}
	// Edited since: take out only our entries.
	out, changed, err := e.remove(now)
	if err != nil {
		return fmt.Errorf("%s: %w", e.path, err)
	}
	switch {
	case !changed:
	case !rec.Existed && rec.Written != nil && e.leavesNothing(out):
		// Setup made the file, and nothing of yours has come into it since.
		p.add("delete "+e.path+", which setup created", func() error { return os.Remove(e.path) })
	default:
		p.add("take out of "+e.path+": "+e.what, func() error { return platform.WriteFile(e.path, out) })
	}
	return nil
}

// forget deletes the setup record, once everything else has been undone.
func (p *Plan) forget(agent string) error {
	path, err := setupRecordPath(agent)
	if err != nil {
		return err
	}
	if len(p.Steps) == 0 {
		// Nothing of ours is left in the agent's files, but the note is: a
		// copy of your config that would otherwise stay for good.
		if fileExists(path) {
			p.add("delete what setup noted in "+path, func() error { return os.Remove(path) })
		}
		return nil
	}
	last := &p.Steps[len(p.Steps)-1]
	do := last.Do
	last.Do = func() error {
		if err := do(); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return nil
}

func opencodeEdit(dir string) configEdit {
	return configEdit{
		agent: "opencode", path: tuiConfigPath(dir),
		what:   fmt.Sprintf("the plugin entry %q", OpencodeEntry),
		add:    func(b []byte) ([]byte, bool, error) { return AddPluginEntry(b, OpencodeEntry) },
		remove: func(b []byte) ([]byte, bool, error) { return RemovePluginEntry(b, OpencodeEntry) },
	}
}

func PlanOpencode(dir string, major int) (Plan, error) {
	p := Plan{after: "Restart OpenCode for this to take effect."}
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	p.WriteFile(filepath.Join(dir, "plugins", "taskmux", "tui.js"), PluginFor(OpencodePlugin, exe))
	if major != 1 {
		return p, nil // version 2 finds it by itself
	}

	return p, p.edit(opencodeEdit(dir))
}

// PluginFor completes a plugin: the part that all of them share, and where
// taskmux is.
func PluginFor(plugin, exe string) string {
	quoted, _ := json.Marshal(exe)
	plugin = strings.Replace(plugin, "//@reporter\n", pluginReporter, 1)
	return strings.Replace(plugin, `"__TASKMUX_EXE__"`, string(quoted), 1)
}

// WriteFile plans a file that is all ours.
func (p *Plan) WriteFile(path, text string) {
	if old, err := os.ReadFile(path); err == nil && string(old) == text {
		return
	}
	p.add("write "+path, func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return platform.WriteFile(path, []byte(text))
	})
}

func (p *Plan) DeleteFile(path string) {
	if !fileExists(path) {
		return
	}
	p.add("delete "+path, func() error {
		if err := os.Remove(path); err != nil {
			return err
		}
		_ = os.Remove(filepath.Dir(path)) // goes only when empty
		return nil
	})
}

// FileStatus is the status of an agent that needs one file of ours.
func FileStatus(agent, path string, text func(exe string) string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return names.NotConnected
	}
	if exe, err := os.Executable(); err == nil && string(b) != text(exe) {
		return Elsewhere + "; run: taskmux setup " + agent
	}
	return "connected"
}

func tuiConfigPath(dir string) string {
	if p := os.Getenv("OPENCODE_TUI_CONFIG"); p != "" {
		return p
	}
	for _, name := range []string{"tui.json", "tui.jsonc"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return filepath.Join(dir, name)
		}
	}
	return filepath.Join(dir, "tui.json")
}

func PlanOpencodeRemove(dir string) (Plan, error) {
	p := Plan{after: "Restart OpenCode for this to take effect."}
	if err := p.undo(opencodeEdit(dir)); err != nil {
		return p, err
	}
	folder := filepath.Join(dir, "plugins", "taskmux")
	if _, err := os.Stat(folder); err == nil {
		p.add("delete the plugin in "+folder, func() error {
			if err := os.Remove(filepath.Join(folder, "tui.js")); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			// These go only when empty, so nothing of yours is deleted.
			_ = os.Remove(folder)
			_ = os.Remove(filepath.Dir(folder))
			return nil
		})
	}
	return p, p.forget("opencode")
}

// PluginEntries parses a config that may contain comments.
func PluginEntries(src []byte) (hujson.Value, []any, bool, error) {
	v, err := hujson.Parse(bytes.TrimPrefix(src, byteOrderMark))
	if err != nil {
		return v, nil, false, err
	}
	std := v.Clone()
	std.Standardize()
	var m map[string]any
	if err := json.Unmarshal(std.Pack(), &m); err != nil {
		return v, nil, false, err
	}
	raw, has := m["plugin"]
	list, ok := raw.([]any)
	if has && !ok {
		return v, nil, false, errors.New(`"plugin" is not a list`)
	}
	return v, list, has, nil
}

func IndexOfEntry(list []any, entry string) int {
	for i, e := range list {
		if e == entry {
			return i
		}
	}
	return -1
}

func AddPluginEntry(src []byte, entry string) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		return []byte(fmt.Sprintf("{\n  \"$schema\": \"https://opencode.ai/tui.json\",\n  \"plugin\": [%q]\n}\n", entry)), true, nil
	}
	v, list, has, err := PluginEntries(src)
	if err != nil {
		return nil, false, err
	}
	if IndexOfEntry(list, entry) >= 0 {
		return src, false, nil
	}
	patch := fmt.Sprintf(`[{"op":"add","path":"/plugin/-","value":%q}]`, entry)
	if !has {
		patch = fmt.Sprintf(`[{"op":"add","path":"/plugin","value":[%q]}]`, entry)
	}
	if err := v.Patch([]byte(patch)); err != nil {
		return nil, false, err
	}
	if o, ok := v.Value.(*hujson.Object); ok && !has && bytes.Contains(src, []byte("\n")) {
		// Give the new setting a line of its own.
		last := &o.Members[len(o.Members)-1]
		last.Name.BeforeExtra = hujson.Extra("\n  ")
		last.Value.BeforeExtra = hujson.Extra(" ")
	}
	return v.Pack(), true, nil
}

func RemovePluginEntry(src []byte, entry string) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		return src, false, nil // an empty file has nothing of ours
	}
	v, list, _, err := PluginEntries(src)
	if err != nil {
		return nil, false, err
	}
	i := IndexOfEntry(list, entry)
	if i < 0 {
		return src, false, nil
	}
	if err := v.Patch([]byte(fmt.Sprintf(`[{"op":"remove","path":"/plugin/%d"}]`, i))); err != nil {
		return nil, false, err
	}
	return v.Pack(), true, nil
}
