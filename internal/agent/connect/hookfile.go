package connect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/tailscale/hujson"
	"golang.org/x/sys/windows"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
)

// HookFile is a config file with a list of hooks for each event, under
// "hooks". Other people's hooks and settings in it are left as they are.
type HookFile struct {
	agent   string
	entries map[string]any // what we add to each event's list
	start   string         // what a new file starts with, as JSON
}

// A command is written without quotes, because agents run it with PowerShell
// or cmd, and those need different ones.
var plainPath = regexp.MustCompile(`^[A-Za-z]:[\\A-Za-z0-9._~+-]+$`)

// PlainExe is the path of an exe, in a form that needs no quotes.
func PlainExe(exe string) (string, error) {
	if !plainPath.MatchString(exe) {
		if long, err := windows.UTF16PtrFromString(exe); err == nil {
			buf := make([]uint16, windows.MAX_PATH)
			if n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf))); err == nil && int(n) < len(buf) {
				exe = windows.UTF16ToString(buf[:n])
			}
		}
	}
	if !plainPath.MatchString(exe) || !ourExe.MatchString(exe) {
		return "", fmt.Errorf("a hook cannot run %s; move taskmux.exe to a folder without spaces or special characters", exe)
	}
	return exe, nil
}

var (
	ourExe     = regexp.MustCompile(`(?i)(^|[\\/])taskmux[^\\/]*\.exe$`)
	ourCommand = regexp.MustCompile(`(?i)(^|[\\/])taskmux[^\\/ ]*\.exe report ([a-z]+)( [A-Za-z]+)?$`)
)

func (f HookFile) ours(command string) bool {
	m := ourCommand.FindStringSubmatch(command)
	return m != nil && m[2] == f.agent
}

// hookEntry is one item of an event's list: a hook, or a group of them.
type hookEntry struct {
	Command string `json:"command"`
	Hooks   []struct {
		Command string `json:"command"`
	} `json:"hooks"`
	raw any
}

// Parse lists the hooks of every event. Settings in "hooks" that are not a
// list are not ours to understand.
func (f HookFile) Parse(src []byte) (v hujson.Value, events map[string][]hookEntry, has bool, err error) {
	if v, err = hujson.Parse(bytes.TrimPrefix(src, byteOrderMark)); err != nil {
		return v, nil, false, err
	}
	std := v.Clone()
	std.Standardize()
	var top struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err = json.Unmarshal(std.Pack(), &top); err != nil {
		return v, nil, false, err
	}
	events = map[string][]hookEntry{}
	for event, raw := range top.Hooks {
		if raw = bytes.TrimSpace(raw); len(raw) == 0 || raw[0] != '[' {
			continue
		}
		var list []json.RawMessage
		if err = json.Unmarshal(raw, &list); err != nil {
			return v, nil, false, err
		}
		events[event] = []hookEntry{}
		for _, item := range list {
			var e hookEntry
			_ = json.Unmarshal(item, &e) // one we can't read is not ours
			_ = json.Unmarshal(item, &e.raw)
			events[event] = append(events[event], e)
		}
	}
	return v, events, top.Hooks != nil, nil
}

func (f HookFile) sorted() []string {
	events := make([]string, 0, len(f.entries))
	for e := range f.entries {
		events = append(events, e)
	}
	sort.Strings(events)
	return events
}

func (f HookFile) UpToDate(events map[string][]hookEntry) bool {
	found := 0
	for event, list := range events {
		for _, e := range list {
			mine := f.ours(e.Command)
			for _, h := range e.Hooks {
				mine = mine || f.ours(h.Command)
			}
			if !mine {
				continue
			}
			b, _ := json.Marshal(f.entries[event])
			var want any
			_ = json.Unmarshal(b, &want)
			if !reflect.DeepEqual(want, e.raw) {
				return false
			}
			found++
		}
	}
	return found == len(f.entries)
}

func (f HookFile) Add(src []byte) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		all := map[string]any{}
		if f.start != "" {
			if err := json.Unmarshal([]byte(f.start), &all); err != nil {
				return nil, false, err
			}
		}
		hooks := map[string]any{}
		for e, entry := range f.entries {
			hooks[e] = []any{entry}
		}
		all["hooks"] = hooks
		b, err := json.MarshalIndent(all, "", "  ")
		return append(b, '\n'), true, err
	}
	_, events, _, err := f.Parse(src)
	if err != nil {
		return nil, false, err
	}
	if f.UpToDate(events) {
		return src, false, nil
	}
	// Replace ours from an earlier setup, for example from another folder.
	clean, _, err := f.Remove(src)
	if err != nil {
		return nil, false, err
	}
	v, events, has, err := f.Parse(clean)
	if err != nil {
		return nil, false, err
	}
	lines := bytes.Contains(src, []byte("\n"))
	if !has {
		if err := v.Patch([]byte(`[{"op":"add","path":"/hooks","value":{}}]`)); err != nil {
			return nil, false, err
		}
		if top, ok := v.Value.(*hujson.Object); ok && lines {
			top.Members[len(top.Members)-1].Name.BeforeExtra = hujson.Extra("\n  ")
		}
	}
	for _, e := range f.sorted() {
		g, err := json.Marshal(f.entries[e])
		if err != nil {
			return nil, false, err
		}
		patch := fmt.Sprintf(`[{"op":"add","path":"/hooks/%s/-","value":%s}]`, e, g)
		if events[e] == nil && v.Find("/hooks/"+e) != nil {
			// Adding would replace it, and it is not ours to understand.
			return nil, false, fmt.Errorf(`"hooks": %q is not a list, so nothing can be added to it`, e)
		}
		if events[e] == nil {
			patch = fmt.Sprintf(`[{"op":"add","path":"/hooks/%s","value":[%s]}]`, e, g)
		}
		if err := v.Patch([]byte(patch)); err != nil {
			return nil, false, err
		}
		if events[e] == nil && lines {
			hooks := v.Find("/hooks").Value.(*hujson.Object)
			hooks.Members[len(hooks.Members)-1].Name.BeforeExtra = hujson.Extra("\n    ")
		}
	}
	return v.Pack(), true, nil
}

func (f HookFile) Remove(src []byte) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		return src, false, nil
	}
	v, events, _, err := f.Parse(src)
	if err != nil {
		return nil, false, err
	}
	drop := func(path string, at ...int) string {
		for _, i := range at {
			path += fmt.Sprintf("/%d", i)
		}
		return fmt.Sprintf(`{"op":"remove","path":%q}`, path)
	}
	var ops []string
	for event, list := range events {
		at := "/hooks/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(event)
		left := len(list)
		var here []string
		for i := len(list) - 1; i >= 0; i-- { // from the end, so indexes stay right
			var mine []string
			for j := len(list[i].Hooks) - 1; j >= 0; j-- {
				if f.ours(list[i].Hooks[j].Command) {
					mine = append(mine, drop(fmt.Sprintf("%s/%d/hooks", at, i), j))
				}
			}
			if f.ours(list[i].Command) || len(mine) > 0 && len(mine) == len(list[i].Hooks) {
				mine = []string{drop(at, i)}
				left--
			}
			here = append(here, mine...)
		}
		if len(here) > 0 && left == 0 {
			here = []string{drop(at)}
		}
		ops = append(ops, here...)
	}
	if len(ops) == 0 {
		return src, false, nil
	}
	if err := v.Patch([]byte("[" + strings.Join(ops, ",") + "]")); err != nil {
		return nil, false, err
	}
	out := v.Pack()
	if _, err := hujson.Parse(out); err != nil {
		return nil, false, errors.New("could not take out the hooks cleanly")
	}
	return out, true, nil
}

func (f HookFile) edit(path string) configEdit {
	return configEdit{
		agent: f.agent, path: path,
		what: fmt.Sprintf("%d hooks that run taskmux report %s", len(f.entries), f.agent),
		add:  f.Add, remove: f.Remove,
	}
}

// hookStatus says whether our hooks are in the file. describe gives the hooks
// for an exe.
func hookStatus(describe func(exe string) (HookFile, error), where func() (string, error)) string {
	path, err := where()
	if err != nil {
		return err.Error()
	}
	exe, err := os.Executable()
	if err != nil {
		return err.Error()
	}
	f, _ := describe(exe) // where taskmux.exe can't be run from, ours are never up to date
	b, err := os.ReadFile(path)
	if err != nil {
		return names.NotConnected
	}
	_, events, _, err := f.Parse(b)
	if err != nil {
		return path + ": " + platform.Clean(err.Error())
	}
	if _, ours, _ := f.Remove(b); !ours {
		return names.NotConnected
	}
	if !f.UpToDate(events) {
		return names.ConnectedElsewhere + "; run: taskmux setup " + f.agent
	}
	return "connected"
}

// setupHooks connects or disconnects an agent that needs nothing special.
func setupHooks(describe func(exe string) (HookFile, error), where func() (string, error), program string, remove bool, after string) (Plan, error) {
	path, err := where()
	if err != nil {
		return Plan{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return Plan{}, err
	}
	f, err := describe(exe)
	if !remove {
		if err != nil {
			return Plan{}, err
		}
		if _, err := programVersion(program, program+" is not on PATH"); err != nil {
			return Plan{}, err
		}
	}
	return PlanHooks(f, path, remove, after)
}

// PlanHooks connects or disconnects an agent that has a hookFile.
func PlanHooks(f HookFile, path string, remove bool, after string) (Plan, error) {
	p := Plan{after: after}
	if !remove {
		return p, p.edit(f.edit(path))
	}
	if err := p.undo(f.edit(path)); err != nil {
		return p, err
	}
	return p, p.forget(f.agent)
}
