# taskmux

`taskmux` shows which coding agents need you and where they are in psmux. Windows only.

It can tell what these are doing: Claude Code, OpenCode, Codex, Copilot CLI, Gemini CLI, pi, Cursor CLI and Antigravity CLI. Other agents in psmux are listed too, but only as "status unknown". The design is in [SPEC.md](SPEC.md).

**Tested with:** psmux 3.4.0, OpenCode 1.19.2 and 2.6.7, Codex 0.180.0, Copilot CLI 1.0.129, Gemini CLI 0.74.1 and pi 0.80.3.

**Not tested with a real session:** Cursor CLI (2026.12.23) and Antigravity CLI (1.6.4), because that needs a sign-in. The programs were started up to their sign-in screens, and their hooks were run by a stand-in.

## Build

```powershell
go build -o taskmux.exe .
```

## Use

```powershell
taskmux                      # print the list once
taskmux ui                   # watch window; press ? for keys
taskmux go <name|id>         # switch psmux to a session
taskmux go --next            # switch to the session that has waited longest
taskmux hide <name|id>       # also: --name <glob>, --cwd <folder>, --agent <name>
taskmux rules                # list hide rules; remove one with: taskmux unhide <number>
```

Options: `--all`, `--psmux` (only sessions in psmux), `--agent a,b`, `--older-than 2h`, `--json`.

In the watch window, `Enter` or a row number switches your last used psmux window to that agent. `o` opens it in the watch window instead; detach to return.

## Dock

```powershell
taskmux dock          # or: taskmux dock right, top, bottom
```

Run it in a terminal of its own, outside psmux. The list stays on one edge and the rest shows the chosen agent, in a normal psmux window. Your agents are never moved, and closing the dock leaves them running.

| Key | Does |
|---|---|
| `Enter` or `1`-`9` | Go to that agent |
| `Right` | Show it, but stay in the list |
| `Alt+a` | From the agent: go to the list, and show it if it is hidden. From the list: hide it, so that the agent fills the window. The only key the dock takes from your agents |
| `e` or `Alt+Shift+arrow` | Move the list to another edge |
| `+` `-` or drag the border | Resize the list |
| `q` | Close the dock |

While the list is hidden, nothing tells you that another agent needs you.

Edge and size are remembered. If a session is also open in another window, psmux makes both the size of the one used last.

## Popup picker

`taskmux pick` shows the list, switches the window it was opened in, and closes. `Esc` closes it without switching. To open it with a key:

```powershell
taskmux setup psmux            # shows the changes and asks first
taskmux setup --remove psmux   # undoes them
```

This adds two keys after your psmux prefix: `g` opens the picker in a popup, and `G` goes straight to the agent that has waited longest. If you already use `g` or `G` there, it changes nothing and prints the lines to add yourself.

## Connect agents

Claude Code needs no setup. The others do:

```powershell
taskmux setup                   # show which agents are connected
taskmux setup gemini            # shows the changes and asks first
taskmux setup --remove gemini   # undoes them
```

Names: `opencode`, `codex`, `copilot`, `gemini`, `pi`, `cursor`, `antigravity`. Restart the agent afterwards.

What setup writes contains the path of `taskmux.exe`, so run it again if you move that file. For all but OpenCode, Copilot CLI and pi, the path may have no spaces or special characters.

A status with a `~` was read from the agent's screen, because the agent did not report it. An update of the agent can break that.

| Agent | Good to know |
|---|---|
| OpenCode | The terminal program, version 1 or 2. Sessions in the desktop app are not shown |
| Codex | 0.180.0 or newer. See below |
| Copilot CLI | A session appears after its first prompt, also after `/clear` |
| Gemini CLI | Runs hooks one at a time and waits for them, about 0.1 seconds each |
| pi | 0.80.3 can briefly show idle while it retries a failed request, and does not say when an extension asks you something |
| Cursor CLI | Permission prompts and questions are only read from the screen |
| Antigravity CLI | Permission prompts are only read from the screen. With its shared server (`agy --server`, Agent View), sessions may not show a status |

### Codex

The next time Codex starts, it says that hooks need review. They do nothing until you trust them there or with `/hooks`, and again after `setup` changes them.

- A session appears after its first prompt.
- Codex windows can share one background server, which does not say which window shows which session. `taskmux` then finds the pane by folder. With two such windows in one folder it shows no pane; start Codex with `--no-daemon` to avoid that.
- After closing such a window, its row can stay as idle for up to 30 minutes.

## Models

Each row shows the session name and then the model, without `claude-`, the provider or the release date. The colour says which agent is running it. `-` means the agent does not say.

| Agent | Model comes from |
|---|---|
| Claude Code | Its session file, so it shows after the first answer |
| Codex, Cursor CLI | Their hooks |
| pi, OpenCode | Their plugin. Run `taskmux setup pi` or `taskmux setup opencode` again after updating `taskmux` |
| Copilot CLI, Gemini CLI, Antigravity CLI, others | Not shown |

## If something is missing

```powershell
taskmux doctor
```

It shows for each agent whether it is installed, connected and when it last reported, and says what to do about problems.

## Other agents

An agent that `taskmux` cannot ask is still listed under UNKNOWN when it runs in a psmux pane. You can go to it, show it in the dock and hide it.

| Status | Means |
|---|---|
| `not connected` | `taskmux setup` can connect this agent |
| `no report yet` | It is connected but has sent nothing. Codex reports from its first prompt; otherwise restart the agent |
| `status unknown` | `taskmux` has no way to ask this agent yet |

Recognised: Aider, Amp, Antigravity, Auggie, Cline, CodeBuddy, Continue, Copilot, Crush, Cursor, Droid, Gemini, Goose, Grok, iFlow, Kilo, Kimi, Kiro, Letta, Mastra Code, oh-my-pi, pi, Qoder, Qwen Code and Vibe. Not found: agents inside WSL or on another machine, and agents outside psmux.

## What is stored

Agents send their status, session ID, title, folder and process ID to files in `~/.taskmux`. For Codex, also the path of its own session file. Prompts, commands and output are never stored. The last problem with a report is in `~/.taskmux/last-report-error.txt`; `taskmux doctor` shows it.

## Settings

Hide rules, the idle cutoff (12 hours by default) and colours are in `~/.taskmux.json`. Sessions that are working or need you are never hidden by age.

```json
{
  "idle_cutoff": "12h",
  "colors": { "needs_you": "#ff7b72", "claude": "bright-cyan", "header": "none" }
}
```

- **Parts:** `needs_you`, `idle`, `working`, `unknown`, `warning`, `text`, `dim`, and the backgrounds `header` and `selected`. Or the name of an agent.
- **Colours:** `#ff7b72`, a terminal colour number (0-255), a name such as `red` or `bright-red`, or `none` for the terminal's own.
- An open window picks up changes by itself. Set `NO_COLOR` to turn all colours off.

## Test

```powershell
go test ./...
```
