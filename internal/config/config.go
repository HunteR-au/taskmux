// Package config reads ~/.taskmux.json, and filters and hides the list with it.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
	"taskmux/internal/session"
	"taskmux/internal/ui/style"
	"taskmux/internal/wsl"
)

const defaultCutoff = "12h"

var byteOrderMark = []byte("\xef\xbb\xbf")

// Rule hides sessions. Exactly one of Session, Name, Cwd and Agent is set.
type Rule struct {
	Session string `json:"session,omitempty"` // "agent/id", this session only
	Label   string `json:"label,omitempty"`   // its name, so the rule can be recognised
	Name    string `json:"name,omitempty"`    // glob
	Cwd     string `json:"cwd,omitempty"`     // folder, including everything inside
	Agent   string `json:"agent,omitempty"`
}

func (r Rule) String() string {
	switch {
	case r.Session != "":
		if r.Label != "" {
			return fmt.Sprintf("session %q (%s)", r.Label, r.Session)
		}
		return "session " + r.Session
	case r.Name != "":
		return fmt.Sprintf("name %q", r.Name)
	case r.Cwd != "":
		return "folder " + r.Cwd
	}
	return "agent " + r.Agent
}

func (r Rule) Valid() bool {
	n := 0
	for _, v := range []string{r.Session, r.Name, r.Cwd, r.Agent} {
		if v != "" {
			n++
		}
	}
	return n == 1
}

func (r Rule) Match(s *session.Session) bool {
	switch {
	case r.Session != "":
		return r.Session == s.Key()
	case r.Name != "":
		return GlobMatch(r.Name, s.Label())
	case r.Cwd != "":
		return platform.InsideFolder(s.Cwd, r.Cwd)
	case r.Agent != "":
		return strings.EqualFold(r.Agent, s.Agent)
	}
	return false
}

// Config is ~/.taskmux.json.
type Config struct {
	IdleCutoff string            `json:"idle_cutoff"` // "0" turns it off
	Rules      []Rule            `json:"rules"`
	Folded     []string          `json:"folded,omitempty"` // groups folded in the interface
	Dock       DockConfig        `json:"dock,omitzero"`
	Colors     map[string]string `json:"colors,omitempty"` // see colors.go
	Editor     EditorConfig      `json:"editor,omitzero"`
	WSL        WSLConfig         `json:"wsl,omitzero"`
	GitLab     []GitLabHost      `json:"gitlab,omitempty"` // for finish --pr

	// For taskmux new.
	Agent     string             `json:"agent,omitempty"`     // the one to start
	Worktrees string             `json:"worktrees,omitempty"` // folder for new worktrees, with {main} and {repo}
	Projects  map[string]Project `json:"projects,omitempty"`  // by the folder of the main checkout
	Programs  []ProgramRule      `json:"programs,omitempty"`  // for every repo

	Cutoff time.Duration `json:"-"`
}

// WSLConfig says which distros of WSL get the helper that taskmux needs to
// see the agents there. Without it, every distro that a psmux pane runs does.
type WSLConfig struct {
	Install *bool    `json:"install,omitempty"` // false: never put it anywhere
	Distros []string `json:"distros,omitempty"` // only into these
}

// Allows tells whether the helper may be put into a distro.
func (c WSLConfig) Allows(distro string) bool {
	if c.Install != nil && !*c.Install {
		return false
	}
	if len(c.Distros) == 0 {
		return true
	}
	for _, d := range c.Distros {
		if strings.EqualFold(d, distro) {
			return true
		}
	}
	return false
}

// Project is what a new worktree of one repo needs.
type Project struct {
	Agent string   `json:"agent,omitempty"`
	Copy  []string `json:"copy,omitempty"`  // files git does not track, as in .gitignore
	Setup []string `json:"setup,omitempty"` // commands

	Programs []ProgramRule `json:"programs,omitempty"` // come before the ones for every repo
}

const DefaultWorktrees = "{main}.worktrees"

// Project finds the settings for a repo.
func (c *Config) Project(main string) Project {
	for dir, p := range c.Projects {
		if platform.SameFolder(wsl.Canonical(filepath.FromSlash(dir)), wsl.Canonical(main)) {
			return p
		}
	}
	return Project{}
}

// FullPath tells whether a folder of the settings is named in full, with
// either kind of slash: on a drive, or on a share, such as the one of a distro
// of WSL (\\wsl.localhost\Ubuntu\home\me\repo). The helper in a distro reads
// the same settings, so this does not ask the system it runs on.
func FullPath(p string) bool {
	p = strings.ReplaceAll(p, "/", `\`)
	if len(p) >= 3 && p[1] == ':' && p[2] == '\\' {
		return p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z'
	}
	server, share, ok := strings.Cut(strings.TrimPrefix(p, `\\`), `\`)
	share, _, _ = strings.Cut(share, `\`)
	return strings.HasPrefix(p, `\\`) && ok && server != "" && share != ""
}

func (c *Config) checkProjects() error {
	if c.Worktrees != "" && !FullPath(strings.ReplaceAll(c.Worktrees, "{main}", `C:\x`)) {
		return errors.New("worktrees: must be a full path, or start with {main}")
	}
	agents := map[string]string{"agent": c.Agent}
	rules := map[string][]ProgramRule{"programs": c.Programs}
	for dir, p := range c.Projects {
		if !FullPath(dir) {
			return fmt.Errorf("projects: %q is not a full path", dir)
		}
		agents["projects: "+dir+": agent"] = p.Agent
		rules["projects: "+dir+": programs"] = p.Programs
	}
	for where, list := range rules {
		for i, r := range list {
			if err := r.check(); err != nil {
				return fmt.Errorf("%s: rule %d: %w", where, i+1, err)
			}
		}
	}
	for where, a := range agents {
		if a != "" && a != names.NoAgent && names.Program(a) == "" {
			return fmt.Errorf("%s: %q is not an agent that taskmux can start", where, a)
		}
	}
	return nil
}

func ConfigPath() (string, error) {
	if p := os.Getenv("TASKMUX_CONFIG"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".taskmux.json"), nil
}

func LoadConfig() (*Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	cfg := &Config{IdleCutoff: defaultCutoff}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		// Some Windows editors put a byte order mark first.
		if err := json.Unmarshal(bytes.TrimPrefix(b, byteOrderMark), cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	if err := cfg.SetCutoff(cfg.IdleCutoff); err != nil {
		return nil, fmt.Errorf("%s: idle_cutoff: %w", p, err)
	}
	for i, r := range cfg.Rules {
		if !r.Valid() {
			return nil, fmt.Errorf("%s: rule %d must have exactly one of session, name, cwd or agent", p, i+1)
		}
	}
	if err := style.Check(cfg.Colors); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if err := cfg.Editor.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if err := cfg.checkGitLab(); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if err := cfg.checkProjects(); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return cfg, nil
}

// UpdateConfig changes the file as it is now, so that the interface and a
// command in another window do not undo each other. A file that cannot be
// read is never overwritten.
func UpdateConfig(change func(*Config)) (*Config, error) {
	// Reading and writing are one step, or the later of two saves at the
	// same moment would undo the earlier one.
	defer platform.Lock("taskmux-config")()
	cfg, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	change(cfg)
	if cfg.Rules == nil {
		cfg.Rules = []Rule{}
	}
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // commands can have && in them
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	old, _ := os.ReadFile(p)
	out, err := withOthers(b.Bytes(), old)
	if err != nil {
		return nil, err
	}
	return cfg, platform.WriteFile(p, out)
}

// withOthers adds to what is written the settings of the old file that this
// version does not know: those of a newer version, or a note of your own.
// They come last. Only the top level is kept this way.
func withOthers(written, old []byte) ([]byte, error) {
	var all map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimPrefix(old, byteOrderMark), &all) != nil {
		return written, nil // no file yet
	}
	known := map[string]bool{}
	for t, i := reflect.TypeFor[Config](), 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		known[name] = true
	}
	var others []string
	for name := range all {
		if !known[strings.ToLower(name)] { // reading does not mind capitals either
			others = append(others, name)
		}
	}
	if len(others) == 0 {
		return written, nil
	}
	sort.Strings(others)
	body := bytes.TrimSpace(bytes.TrimSuffix(bytes.TrimSpace(written), []byte("}")))
	for _, name := range others {
		if !bytes.HasSuffix(body, []byte("{")) {
			body = append(body, ',')
		}
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		body = append(append(append(body, key...), ':'), all[name]...)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, append(body, '}'), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func (c *Config) SetCutoff(v string) error {
	d, err := ParseAge(v)
	if err != nil {
		return err
	}
	c.IdleCutoff, c.Cutoff = v, d
	return nil
}

// ParseAge accepts Go durations plus whole days, such as "2d".
func ParseAge(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	var d time.Duration
	var err error
	if n, ok := strings.CutSuffix(v, "d"); ok {
		d, err = time.ParseDuration(n + "h")
		d *= 24
	} else {
		d, err = time.ParseDuration(v)
	}
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a duration like 30m, 12h or 2d", v)
	}
	return d, nil
}

func (c *Config) AddRule(r Rule) {
	for _, old := range c.Rules {
		if old == r {
			return
		}
	}
	c.Rules = append(c.Rules, r)
}

func (c *Config) RemoveRules(drop func(Rule) bool) {
	kept := []Rule{}
	for _, r := range c.Rules {
		if !drop(r) {
			kept = append(kept, r)
		}
	}
	c.Rules = kept
}

// hiddenReason says why a session is hidden, or returns "". The age cutoff
// applies to idle sessions only, and only when the idle time is known.
func (c *Config) hiddenReason(s *session.Session, now time.Time) string {
	for _, r := range c.Rules {
		if r.Match(s) {
			return r.String()
		}
	}
	if c.Cutoff > 0 && s.Status == session.Idle && !s.Since.IsZero() && now.Sub(s.Since) > c.Cutoff {
		return "idle over " + c.IdleCutoff
	}
	return ""
}

func (c *Config) IsFolded(st session.Status) bool {
	for _, f := range c.Folded {
		if f == st.String() {
			return true
		}
	}
	return false
}

func (c *Config) ToggleFold(st session.Status) {
	var kept []string
	for _, f := range c.Folded {
		if f != st.String() {
			kept = append(kept, f)
		}
	}
	if len(kept) == len(c.Folded) {
		kept = append(kept, st.String())
	}
	c.Folded = kept
}

// GlobMatch is case-insensitive; * matches anything and ? one character.
func GlobMatch(pattern, s string) bool {
	q := regexp.QuoteMeta(pattern)
	q = strings.ReplaceAll(strings.ReplaceAll(q, `\*`, `.*`), `\?`, `.`)
	re, err := regexp.Compile(`(?is)^` + q + `$`)
	return err == nil && re.MatchString(s)
}

// LoadWithCutoff loads the config for showing a list, with --older-than taking
// precedence.
func LoadWithCutoff(older string) (*Config, error) {
	cfg, err := LoadConfig()
	if err == nil && older != "" {
		err = cfg.SetCutoff(older)
	}
	if err == nil {
		style.Use(cfg.Colors)
	}
	return cfg, err
}
