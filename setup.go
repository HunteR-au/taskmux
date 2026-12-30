package main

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
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tailscale/hujson"
)

//go:embed plugins/reporter.js
var pluginReporter string

//go:embed plugins/opencode.js
var opencodePlugin string

// opencodeEntry is relative to tui.json, so it survives moving the folder.
const opencodeEntry = "./plugins/taskmux/tui.js"

// connection is something that `taskmux setup` can connect.
type connection struct {
	name    string
	program string // what to look for on PATH; empty for psmux itself
	setup   func(remove bool) (plan, error)
	status  func() string // starts with "connected" when it is
}

var connections = []connection{
	{"opencode", "opencode", opencodeSetup, opencodeStatus},
	{"codex", "codex", codexSetup, codexStatus},
	{"antigravity", "agy", antigravitySetup, antigravityStatus},
	{"copilot", "copilot", copilotSetup, copilotStatus},
	{"cursor", "cursor-agent", cursorSetup, cursorStatus},
	{"gemini", "gemini", geminiSetup, geminiStatus},
	{"pi", "pi", piSetup, piStatus},
	{"psmux", "", psmuxSetup, psmuxStatus},
}

func connectionOf(name string) *connection {
	for i := range connections {
		if connections[i].name == name {
			return &connections[i]
		}
	}
	return nil
}

var stdin = bufio.NewReader(os.Stdin)

// confirm asks a question; anything but yes is no.
func confirm(question string) bool {
	defer lineInput(os.Stdin)()
	fmt.Print(question + " [y/N] ")
	answer, err := stdin.ReadString('\n')
	if err != nil {
		fmt.Println()
	}
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

func runSetup(args []string) error {
	fs := newFlags()
	remove := fs.Bool("remove", false, "")
	yes := fs.Bool("yes", false, "")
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
	if agent == "" {
		fmt.Printf("%-12s%s\n", "claude", "always connected")
		for _, c := range connections {
			fmt.Printf("%-12s%s\n", c.name, c.status())
		}
		return nil
	}
	if agent == "claude" {
		fmt.Println("Claude Code needs no setup.")
		return nil
	}
	c := connectionOf(agent)
	if c == nil {
		var names []string
		for _, c := range connections {
			names = append(names, c.name)
		}
		return fmt.Errorf("cannot connect %q; only %s", agent, strings.Join(names, ", "))
	}
	p, err := c.setup(*remove)
	if err != nil {
		return err
	}
	if len(p.steps) == 0 {
		fmt.Println("Nothing to change.")
		return nil
	}
	fmt.Println("This will:")
	for _, s := range p.steps {
		fmt.Println("  -", s.text)
	}
	if !*yes {
		if !confirm("Go ahead?") {
			return errors.New("nothing was changed")
		}
	}
	for _, s := range p.steps {
		if err := s.do(); err != nil {
			return fmt.Errorf("%s: %w", s.text, err)
		}
	}
	fmt.Println("Done.", p.after)
	return nil
}

type step struct {
	text string
	do   func() error
}

type plan struct {
	steps []step
	after string // what is left for the user to do
}

func (p *plan) add(text string, do func() error) { p.steps = append(p.steps, step{text, do}) }

func opencodeSetup(remove bool) (plan, error) {
	dir, err := opencodeDir()
	if err != nil {
		return plan{}, err
	}
	if remove {
		return planOpencodeRemove(dir)
	}
	v, err := programVersion("opencode", "the opencode terminal program is not on PATH (sessions in the OpenCode desktop app cannot be connected)")
	if err != nil {
		return plan{}, err
	}
	if v[0] < 1 || v[0] > 2 {
		return plan{}, fmt.Errorf("OpenCode %d.%d.%d is not supported, only versions 1 and 2", v[0], v[1], v[2])
	}
	return planOpencode(dir, v[0])
}

func opencodeDir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "opencode"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config", "opencode"), err
}

var versionNumber = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func programVersion(name, missing string) (v [3]int, err error) {
	bin, err := exec.LookPath(name)
	if err != nil {
		return v, errors.New(missing)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := quietCommand(ctx, bin, "--version").Output()
	if err != nil {
		return v, fmt.Errorf("%s --version: %s", name, commandError(err))
	}
	m := versionNumber.FindSubmatch(out)
	if m == nil {
		return v, fmt.Errorf("%s --version printed %q", name, clean(string(out)))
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
	return fileStatus("opencode", filepath.Join(dir, "plugins", "taskmux", "tui.js"), func(exe string) string { return pluginFor(opencodePlugin, exe) })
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
	d, err := dataDir()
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
	return writeFile(path, b)
}

// configEdit is a change to one of an agent's config files. add and remove
// return the new contents, and whether anything changed.
type configEdit struct {
	agent, path string
	what        string // what is added, for the user
	add, remove func([]byte) ([]byte, bool, error)
}

func (p *plan) edit(e configEdit) error {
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
		return writeFile(e.path, rec.Written)
	})
	return nil
}

func (p *plan) undo(e configEdit) error {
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
			p.add("put "+e.path+" back as it was", func() error { return writeFile(e.path, rec.Original) })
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
	if changed {
		p.add("take out of "+e.path+": "+e.what, func() error { return writeFile(e.path, out) })
	}
	return nil
}

// forget deletes the setup record, once everything else has been undone.
func (p *plan) forget(agent string) error {
	path, err := setupRecordPath(agent)
	if err != nil || len(p.steps) == 0 {
		return err
	}
	last := &p.steps[len(p.steps)-1]
	do := last.do
	last.do = func() error {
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
		what:   fmt.Sprintf("the plugin entry %q", opencodeEntry),
		add:    func(b []byte) ([]byte, bool, error) { return addPluginEntry(b, opencodeEntry) },
		remove: func(b []byte) ([]byte, bool, error) { return removePluginEntry(b, opencodeEntry) },
	}
}

func planOpencode(dir string, major int) (plan, error) {
	p := plan{after: "Restart OpenCode for this to take effect."}
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	p.writeFile(filepath.Join(dir, "plugins", "taskmux", "tui.js"), pluginFor(opencodePlugin, exe))
	if major != 1 {
		return p, nil // version 2 finds it by itself
	}

	return p, p.edit(opencodeEdit(dir))
}

// pluginFor completes a plugin: the part that all of them share, and where
// taskmux.exe is.
func pluginFor(plugin, exe string) string {
	quoted, _ := json.Marshal(exe)
	plugin = strings.Replace(plugin, "//@reporter\n", pluginReporter, 1)
	return strings.Replace(plugin, `"__TASKMUX_EXE__"`, string(quoted), 1)
}

// writeFile plans a file that is all ours.
func (p *plan) writeFile(path, text string) {
	if old, err := os.ReadFile(path); err == nil && string(old) == text {
		return
	}
	p.add("write "+path, func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return writeFile(path, []byte(text))
	})
}

func (p *plan) deleteFile(path string) {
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

// fileStatus is the status of an agent that needs one file of ours.
func fileStatus(agent, path string, text func(exe string) string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return notConnected
	}
	if exe, err := os.Executable(); err == nil && string(b) != text(exe) {
		return connectedElsewhere + "; run: taskmux setup " + agent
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

func planOpencodeRemove(dir string) (plan, error) {
	p := plan{after: "Restart OpenCode for this to take effect."}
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

// pluginEntries parses a config that may contain comments.
func pluginEntries(src []byte) (hujson.Value, []any, bool, error) {
	v, err := hujson.Parse(src)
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

func indexOfEntry(list []any, entry string) int {
	for i, e := range list {
		if e == entry {
			return i
		}
	}
	return -1
}

func addPluginEntry(src []byte, entry string) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		return []byte(fmt.Sprintf("{\n  \"$schema\": \"https://opencode.ai/tui.json\",\n  \"plugin\": [%q]\n}\n", entry)), true, nil
	}
	v, list, has, err := pluginEntries(src)
	if err != nil {
		return nil, false, err
	}
	if indexOfEntry(list, entry) >= 0 {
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

func removePluginEntry(src []byte, entry string) ([]byte, bool, error) {
	v, list, _, err := pluginEntries(src)
	if err != nil {
		return nil, false, err
	}
	i := indexOfEntry(list, entry)
	if i < 0 {
		return src, false, nil
	}
	if err := v.Patch([]byte(fmt.Sprintf(`[{"op":"remove","path":"/plugin/%d"}]`, i))); err != nil {
		return nil, false, err
	}
	return v.Pack(), true, nil
}
