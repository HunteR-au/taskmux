// Package names knows the coding agents, and recognizes their processes.
package names

// Programs are agents with a program of their own.
var Programs = map[string]string{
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

// Scripts are agents that run in node or bun, by a part of the script's
// path: the npm package, or the folder of their own installer.
var Scripts = map[string]string{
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

// NoAgent as the name of an agent means: only a shell.
const NoAgent = "none"

// Program is the program that starts an agent, or "".
func Program(agent string) string {
	if program := ConnectPrograms[agent]; program != "" {
		return program
	}
	if Programs[agent] != "" {
		return agent
	}
	// An agent whose program has another name, such as kiro and kiro-cli.
	// Of several programs, the shortest name is the one to type.
	found := ""
	for program, name := range Programs {
		if name == agent && (found == "" || len(program) < len(found) || len(program) == len(found) && program < found) {
			found = program
		}
	}
	return found
}

// ConnectPrograms is what to look for on PATH for each agent that `taskmux
// setup` can connect.
var ConnectPrograms = map[string]string{
	"opencode":    "opencode",
	"codex":       "codex",
	"antigravity": "agy",
	"copilot":     "copilot",
	"cursor":      "cursor-agent",
	"gemini":      "gemini",
	"pi":          "pi",
}
