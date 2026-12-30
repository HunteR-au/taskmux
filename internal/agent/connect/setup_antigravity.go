package connect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tailscale/hujson"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
)

// Antigravity's hooks file has a named set of hooks for each program that
// adds some. Ours is all in one set, so there is no need to look at others.
const antigravitySet = "taskmux"

func antigravityHooks(exe string) map[string]any {
	run := func(event string) hookCommand {
		return hookCommand{Type: "command", Command: exe + " report antigravity " + event, Timeout: 5}
	}
	return map[string]any{
		"SessionStart":  []any{run("SessionStart")},
		"PreInvocation": []any{run("PreInvocation")},
		"PreToolUse":    []any{hookGroup{Matcher: "ask_question", Hooks: []hookCommand{run("PreToolUse")}}},
		"Stop":          []any{run("Stop")},
	}
}

func antigravityPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".gemini", "config", "hooks.json"), err
}

// antigravitySets lists the names in the file, in order.
func antigravitySets(src []byte) (hujson.Value, *hujson.Object, map[string]any, error) {
	v, err := hujson.Parse(bytes.TrimPrefix(src, byteOrderMark))
	if err != nil {
		return v, nil, nil, err
	}
	std := v.Clone()
	std.Standardize()
	var sets map[string]any
	if err := json.Unmarshal(std.Pack(), &sets); err != nil {
		return v, nil, nil, err
	}
	o, ok := v.Value.(*hujson.Object)
	if !ok {
		return v, nil, nil, fmt.Errorf("it holds no hooks")
	}
	return v, o, sets, nil
}

func AddAntigravity(src []byte, exe string) ([]byte, bool, error) {
	ours := antigravityHooks(exe)
	if len(bytes.TrimSpace(src)) == 0 {
		b, err := json.MarshalIndent(map[string]any{antigravitySet: ours}, "", "  ")
		return append(b, '\n'), true, err
	}
	v, o, sets, err := antigravitySets(src)
	if err != nil {
		return nil, false, err
	}
	b, err := json.Marshal(ours)
	if err != nil {
		return nil, false, err
	}
	if old, _ := json.Marshal(sets[antigravitySet]); sameJSON(old, b) {
		return src, false, nil
	}
	if err := v.Patch([]byte(fmt.Sprintf(`[{"op":"add","path":"/%s","value":%s}]`, antigravitySet, b))); err != nil {
		return nil, false, err
	}
	if sets[antigravitySet] == nil && bytes.Contains(src, []byte("\n")) {
		o.Members[len(o.Members)-1].Name.BeforeExtra = hujson.Extra("\n  ")
	}
	return v.Pack(), true, nil
}

func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	a, _ = json.Marshal(x)
	b, _ = json.Marshal(y)
	return bytes.Equal(a, b)
}

func RemoveAntigravity(src []byte) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		return src, false, nil
	}
	v, _, sets, err := antigravitySets(src)
	if err != nil {
		return nil, false, err
	}
	if sets[antigravitySet] == nil {
		return src, false, nil
	}
	if err := v.Patch([]byte(`[{"op":"remove","path":"/` + antigravitySet + `"}]`)); err != nil {
		return nil, false, err
	}
	return v.Pack(), true, nil
}

func antigravitySetup(remove bool) (Plan, error) {
	p := Plan{after: "Restart Antigravity CLI for this to take effect."}
	path, err := antigravityPath()
	if err != nil {
		return p, err
	}
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	exe, err = PlainExe(exe)
	e := configEdit{
		agent: "antigravity", path: path,
		what:   fmt.Sprintf("a set of hooks named %q", antigravitySet),
		add:    func(b []byte) ([]byte, bool, error) { return AddAntigravity(b, exe) },
		remove: RemoveAntigravity,
	}
	if remove {
		if err := p.undo(e); err != nil {
			return p, err
		}
		return p, p.forget(e.agent)
	}
	if err != nil {
		return p, err
	}
	if _, err := programVersion("agy", "agy is not on PATH"); err != nil {
		return p, err
	}
	return p, p.edit(e)
}

func antigravityStatus() string {
	path, err := antigravityPath()
	if err != nil {
		return err.Error()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return names.NotConnected
	}
	if _, ours, err := RemoveAntigravity(b); err != nil {
		return path + ": " + platform.Clean(err.Error())
	} else if !ours {
		return names.NotConnected
	}
	if exe, err := os.Executable(); err == nil {
		exe, _ = PlainExe(exe)
		if _, changed, _ := AddAntigravity(b, exe); changed {
			return names.ConnectedElsewhere + "; run: taskmux setup antigravity"
		}
	}
	return "connected"
}
