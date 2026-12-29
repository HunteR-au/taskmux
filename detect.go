package main

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Agents that do not tell us anything are found by the program that runs in a
// pane. That says nothing about what they are doing, so their status is
// unknown.

// agentPrograms are agents with a program of their own.
var agentPrograms = map[string]string{
	"agy":           "antigravity",
	"aider":         "aider",
	"amp":           "amp",
	"claude":        "claude",
	"cline":         "cline",
	"codex":         "codex",
	"copilot":       "copilot",
	"crush":         "crush",
	"cursor-agent":  "cursor",
	"droid":         "droid",
	"gemini":        "gemini",
	"goose":         "goose",
	"grok":          "grok",
	"grok-thin":     "grok",
	"kilo":          "kilo",
	"kimi":          "kimi",
	"kimi-cli":      "kimi",
	"kiro-cli":      "kiro",
	"kiro-cli-chat": "kiro",
	"omp":           "omp",
	"opencode":      "opencode",
	"pi":            "pi",
	"qodercli":      "qoder",
	"qwen":          "qwen",
	"vibe":          "vibe",
}

// agentScripts are agents that run in node or bun, by a part of the script's
// path: the npm package, or the folder of their own installer.
var agentScripts = map[string]string{
	"/cursor-agent/versions/":                        "cursor",
	"/node_modules/@augmentcode/auggie/":             "auggie",
	"/node_modules/@charmland/crush/":                "crush",
	"/node_modules/@continuedev/cli/":                "continue",
	"/node_modules/@earendil-works/pi-coding-agent/": "pi",
	"/node_modules/@factory/cli/":                    "droid",
	"/node_modules/@github/copilot/":                 "copilot",
	"/node_modules/@google/gemini-cli/":              "gemini",
	"/node_modules/@iflow-ai/iflow-cli/":             "iflow",
	"/node_modules/@kilocode/cli/":                   "kilo",
	"/node_modules/@letta-ai/letta-code/":            "letta",
	"/node_modules/@mariozechner/pi-coding-agent/":   "pi",
	"/node_modules/@moonshot-ai/kimi-code/":          "kimi",
	"/node_modules/@oh-my-pi/pi-coding-agent/":       "omp",
	"/node_modules/@openai/codex/":                   "codex",
	"/node_modules/@qoder-ai/qodercli/":              "qoder",
	"/node_modules/@qwen-code/qwen-code/":            "qwen",
	"/node_modules/@tencent-ai/codebuddy-code/":      "codebuddy",
	"/node_modules/@vibe-kit/grok-cli/":              "grok",
	"/node_modules/@xai-official/grok/":              "grok",
	"/node_modules/cline/":                           "cline",
	"/node_modules/droid/":                           "droid",
	"/node_modules/mastracode/":                      "mastracode",
	"/node_modules/opencode-ai/":                     "opencode",
}

// agentModules are agents that run in python, by script or module name.
var agentModules = map[string]string{
	"aider": "aider", "kimi": "kimi", "kimi-cli": "kimi", "kimi_cli": "kimi", "vibe": "vibe",
}

// Commands that serve other programs, and are not a session on screen.
var serverCommands = map[string]bool{
	"acp": true, "app-server": true, "daemon": true, "mcp": true, "mcp-server": true, "serve": true, "server": true, "web": true,
}

func programName(exe string) string {
	return strings.TrimSuffix(strings.ToLower(path.Base(strings.ReplaceAll(exe, `\`, "/"))), ".exe")
}

func isInterpreter(name string) bool {
	return name == "node" || name == "bun" || name == "deno" || strings.HasPrefix(name, "python")
}

// agentOf names the agent that a process is, or returns "". The arguments
// are only looked at when the program's name does not settle it.
func agentOf(name string, args func() []string) string {
	name = programName(name)
	agent := agentPrograms[name]
	if agent == "" && !isInterpreter(name) {
		return ""
	}
	rest := args()
	if len(rest) > 0 {
		rest = rest[1:]
	}
	if agent == "" {
		agent, rest = agentInScript(rest)
	}
	if agent == "codex" && contains(rest, "app-server") {
		return ""
	}
	for _, a := range rest {
		if !strings.HasPrefix(a, "-") {
			if serverCommands[a] {
				return ""
			}
			break
		}
	}
	return agent
}

func contains(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// agentInScript looks at the script an interpreter runs, and returns the
// arguments after it. Later arguments are the user's and are never matched.
func agentInScript(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-m" && i+1 < len(args): // python
			return agentModules[args[i+1]], args[i+2:]
		case a == "-r", a == "--require", a == "--import", a == "--loader", a == "--experimental-loader", a == "-C", a == "--conditions", a == "-X", a == "-W":
			i++ // has a value
		case strings.HasPrefix(a, "-"), a == "run":
		default:
			script := strings.ToLower(strings.ReplaceAll(a, `\`, "/"))
			for part, agent := range agentScripts {
				if strings.Contains(script, part) {
					return agent, args[i+1:]
				}
			}
			name := strings.TrimSuffix(strings.TrimSuffix(programName(script), ".py"), "-script")
			return agentModules[name], args[i+1:]
		}
	}
	return "", nil
}

// panesByConsole lets the pane of any program be looked up by its console.
func panesByConsole(panes []*Pane) map[uint32]*Pane {
	byHost := map[uint32]*Pane{}
	for _, p := range panes {
		if h := consoleHost(p.PID); h != 0 {
			byHost[h] = p
		}
	}
	return byHost
}

// running is a program found in a pane.
type running struct {
	pid     uint32
	name    string
	started int64
	pane    *Pane
}

// candidates are the programs in panes that could be an agent.
func candidates(table map[uint32]process, byHost map[uint32]*Pane) []running {
	var out []running
	for pid, proc := range table {
		name := programName(proc.name)
		if agentPrograms[name] == "" && !isInterpreter(name) {
			continue
		}
		p := byHost[consoleHost(pid)]
		if p == nil {
			continue
		}
		if started, ok := processStart(pid); ok {
			out = append(out, running{pid, name, started, p})
		}
	}
	return out
}

// detect picks the agent of each pane: the one that started first. Others in
// the same pane were started by it, as part of its work.
func detect(programs []running, args func(uint32) []string) []*Session {
	sort.Slice(programs, func(i, j int) bool { return programs[i].started < programs[j].started })
	seen := map[*Pane]bool{}
	var found []*Session
	for _, r := range programs {
		if seen[r.pane] {
			continue
		}
		agent := agentOf(r.name, func() []string { return args(r.pid) })
		if agent == "" {
			continue
		}
		seen[r.pane] = true
		found = append(found, &Session{
			Agent: agent, PID: r.pid, Status: Unknown, Cwd: clean(r.pane.Path), Pane: r.pane, found: true,
			// With the start time, so that hiding it cannot hide a later
			// process that gets the same number.
			ID: fmt.Sprintf("pid-%d-%x", r.pid, r.started/1e6),
		})
	}
	return found
}

// uncovered leaves out the found agents that a better source also lists.
func uncovered(found, sessions []*Session, table map[uint32]process) []*Session {
	var out []*Session
	for _, f := range found {
		if _, alive := table[f.PID]; !alive {
			continue
		}
		covered := false
		for _, s := range sessions {
			samePane := s.Pane != nil && s.Pane.Server == f.Pane.Server && s.Pane.PID == f.Pane.PID && s.Host != "background"
			// A session's process can be one that the found one started.
			if samePane || s.Agent == f.Agent && s.PID != 0 && isUnder(table, s.PID, f.PID) {
				covered = true
			}
		}
		if !covered {
			out = append(out, f)
		}
	}
	return out
}

const (
	notConnected = "not connected"
	noReport     = "no report yet"

	connectedElsewhere = "connected to another taskmux.exe or an older version"
)

// explain says why the status of the found agents is unknown.
func explain(found []*Session) {
	why := map[string]string{}
	for _, s := range found {
		c := connectionOf(s.Agent)
		if c == nil {
			continue
		}
		if why[s.Agent] == "" {
			why[s.Agent] = notConnected
			if strings.HasPrefix(c.status(), "connected") {
				why[s.Agent] = noReport
			}
		}
		s.Reason = why[s.Agent]
	}
}

// setupHint tells how to connect an agent, if that is possible.
func setupHint(sessions ...*Session) string {
	for _, s := range sessions {
		if s != nil && s.Status == Unknown && s.Reason == notConnected {
			return "to see what " + s.Agent + " is doing: taskmux setup " + s.Agent
		}
	}
	return ""
}
