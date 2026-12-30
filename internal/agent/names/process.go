package names

import (
	"strings"

	"taskmux/internal/platform"
)

// Modules are agents that run in python, by script or module name.
var Modules = map[string]string{
	"aider": "aider", "kimi": "kimi", "kimi-cli": "kimi", "kimi_cli": "kimi", "vibe": "vibe",
}

// Commands that serve other programs, and are not a session on screen.
var serverCommands = map[string]bool{
	"acp": true, "app-server": true, "daemon": true, "mcp": true, "mcp-server": true, "serve": true, "server": true, "web": true,
}

func IsInterpreter(name string) bool {
	return name == "node" || name == "bun" || name == "deno" || strings.HasPrefix(name, "python")
}

// Of names the agent that a process is, or returns "". The arguments
// are only looked at when the program's name does not settle it.
func Of(name string, args func() []string) string {
	name = platform.ProgramName(name)
	agent := Programs[name]
	if agent == "" && !IsInterpreter(name) {
		return ""
	}
	rest := args()
	if len(rest) > 0 {
		rest = rest[1:]
	}
	if agent == "" {
		agent, rest = agentInScript(rest)
	}
	if agent == "codex" && Contains(rest, "app-server") {
		return ""
	}
	// The first word that is not an option says what it does. A word right
	// after an option can be that option's value, as in `-m gpt-5 mcp`, so
	// the search goes on past it.
	value := false
	for _, a := range rest {
		if strings.HasPrefix(a, "-") {
			value = !strings.Contains(a, "=")
			continue
		}
		if serverCommands[a] {
			return ""
		}
		if !value {
			break
		}
		value = false
	}
	return agent
}

func Contains(args []string, want string) bool {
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
			return Modules[args[i+1]], args[i+2:]
		case a == "-r", a == "--require", a == "--import", a == "--loader", a == "--experimental-loader", a == "-C", a == "--conditions", a == "-X", a == "-W":
			i++ // has a value
		case strings.HasPrefix(a, "-"), a == "run":
		default:
			script := strings.ToLower(strings.ReplaceAll(a, `\`, "/"))
			for part, agent := range Scripts {
				if strings.Contains(script, part) {
					return agent, args[i+1:]
				}
			}
			name := strings.TrimSuffix(strings.TrimSuffix(platform.ProgramName(script), ".py"), "-script")
			return Modules[name], args[i+1:]
		}
	}
	return "", nil
}

const (
	NotConnected = "not connected"
	NoReport     = "no report yet"

	ConnectedElsewhere = "connected to another taskmux.exe or an older version"
)
