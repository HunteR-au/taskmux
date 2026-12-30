package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const defaultCutoff = "12h"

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

func (r Rule) valid() bool {
	n := 0
	for _, v := range []string{r.Session, r.Name, r.Cwd, r.Agent} {
		if v != "" {
			n++
		}
	}
	return n == 1
}

func (r Rule) match(s *Session) bool {
	switch {
	case r.Session != "":
		return r.Session == s.Key()
	case r.Name != "":
		return globMatch(r.Name, s.Label())
	case r.Cwd != "":
		return insideFolder(s.Cwd, r.Cwd)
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

	// For taskmux new.
	Agent     string             `json:"agent,omitempty"`     // the one to start
	Worktrees string             `json:"worktrees,omitempty"` // folder for new worktrees, with {main} and {repo}
	Projects  map[string]Project `json:"projects,omitempty"`  // by the folder of the main checkout
	Programs  []ProgramRule      `json:"programs,omitempty"`  // for every repo

	cutoff time.Duration
}

// Project is what a new worktree of one repo needs.
type Project struct {
	Agent string   `json:"agent,omitempty"`
	Copy  []string `json:"copy,omitempty"`  // files git does not track, as in .gitignore
	Setup []string `json:"setup,omitempty"` // commands

	Programs []ProgramRule `json:"programs,omitempty"` // come before the ones for every repo
}

const defaultWorktrees = "{main}.worktrees"

// project finds the settings for a repo.
func (c *Config) project(main string) Project {
	for dir, p := range c.Projects {
		if sameFolder(filepath.FromSlash(dir), main) {
			return p
		}
	}
	return Project{}
}

func (c *Config) checkProjects() error {
	if c.Worktrees != "" && !filepath.IsAbs(filepath.FromSlash(strings.ReplaceAll(c.Worktrees, "{main}", `C:\x`))) {
		return errors.New("worktrees: must be a full path, or start with {main}")
	}
	agents := map[string]string{"agent": c.Agent}
	rules := map[string][]ProgramRule{"programs": c.Programs}
	for dir, p := range c.Projects {
		if !filepath.IsAbs(filepath.FromSlash(dir)) {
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
		if a != "" && a != noAgent && agentProgram(a) == "" {
			return fmt.Errorf("%s: %q is not an agent that taskmux can start", where, a)
		}
	}
	return nil
}

func configPath() (string, error) {
	if p := os.Getenv("TASKMUX_CONFIG"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".taskmux.json"), nil
}

func loadConfig() (*Config, error) {
	p, err := configPath()
	if err != nil {
		return nil, err
	}
	cfg := &Config{IdleCutoff: defaultCutoff}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	if err := cfg.setCutoff(cfg.IdleCutoff); err != nil {
		return nil, fmt.Errorf("%s: idle_cutoff: %w", p, err)
	}
	for i, r := range cfg.Rules {
		if !r.valid() {
			return nil, fmt.Errorf("%s: rule %d must have exactly one of session, name, cwd or agent", p, i+1)
		}
	}
	if err := checkColors(cfg.Colors); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if err := cfg.checkProjects(); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return cfg, nil
}

// updateConfig changes the file as it is now, so that the interface and a
// command in another window do not undo each other. A file that cannot be
// read is never overwritten.
func updateConfig(change func(*Config)) (*Config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	change(cfg)
	if cfg.Rules == nil {
		cfg.Rules = []Rule{}
	}
	p, err := configPath()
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
	return cfg, writeFile(p, b.Bytes())
}

func (c *Config) setCutoff(v string) error {
	d, err := parseAge(v)
	if err != nil {
		return err
	}
	c.IdleCutoff, c.cutoff = v, d
	return nil
}

// parseAge accepts Go durations plus whole days, such as "2d".
func parseAge(v string) (time.Duration, error) {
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

func (c *Config) addRule(r Rule) {
	for _, old := range c.Rules {
		if old == r {
			return
		}
	}
	c.Rules = append(c.Rules, r)
}

func (c *Config) removeRules(drop func(Rule) bool) {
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
func (c *Config) hiddenReason(s *Session, now time.Time) string {
	for _, r := range c.Rules {
		if r.match(s) {
			return r.String()
		}
	}
	if c.cutoff > 0 && s.Status == Idle && !s.Since.IsZero() && now.Sub(s.Since) > c.cutoff {
		return "idle over " + c.IdleCutoff
	}
	return ""
}

func (c *Config) isFolded(st Status) bool {
	for _, f := range c.Folded {
		if f == st.String() {
			return true
		}
	}
	return false
}

func (c *Config) toggleFold(st Status) {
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

// globMatch is case-insensitive; * matches anything and ? one character.
func globMatch(pattern, s string) bool {
	q := regexp.QuoteMeta(pattern)
	q = strings.ReplaceAll(strings.ReplaceAll(q, `\*`, `.*`), `\?`, `.`)
	re, err := regexp.Compile(`(?is)^` + q + `$`)
	return err == nil && re.MatchString(s)
}

func insideFolder(dir, parent string) bool {
	if dir == "" || parent == "" {
		return false
	}
	norm := func(p string) string {
		return strings.TrimRight(strings.ToLower(filepath.Clean(p)), `\/`) + string(filepath.Separator)
	}
	return strings.HasPrefix(norm(dir), norm(parent))
}
