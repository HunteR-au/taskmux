# taskmux: agent status for psmux

2026-12-29. All steps of the build order are done.

## Goal

One command that shows which coding agents need attention and where they are in psmux, whatever agent each pane runs, without the sessions you don't care about.

It is used in three ways: a quick printed table, a **watch window** on the side, or a **dock** that stays on one edge while the rest of the window shows the chosen agent.

**Not in v1:** creating or killing sessions, worktrees, typing to an agent from the list, a daemon.

## Commands

| Command | Does |
|---|---|
| `taskmux` | Print the grouped table once, with hide rules applied |
| `taskmux ui` | Full-screen keyboard interface (the watch window) |
| `taskmux dock [left\|right\|top\|bottom]` | List on one edge, chosen agent in the rest. Default `left` |
| `taskmux pick` | Same list, but closes after you choose. Made for a psmux popup key |
| `taskmux --all` | Include hidden sessions, with the reason |
| `taskmux --agent opencode,codex` | Only these agents |
| `taskmux --older-than 2h` | Override the age cutoff for this run (`0` turns it off) |
| `taskmux --psmux` | Only sessions located in a psmux pane |
| `taskmux --json` | Same rows as JSON |
| `taskmux hide <target>` | Hide one session, by name or session ID |
| `taskmux hide --name <glob>` / `--cwd <path>` / `--agent <name>` | Hide everything matching, including future sessions |
| `taskmux rules` / `taskmux unhide <rule number>` | List or remove hide rules |
| `taskmux go <target>` | Switch psmux to that pane, by name or session ID |
| `taskmux go --next` | Switch to the agent that has waited longest. Made for a psmux key |
| `taskmux setup [agent]` / `setup --remove [agent]` | Connect or disconnect agents |
| `taskmux doctor` | Per agent: installed, connected, last report received. Also psmux, the settings, and what to do about problems |
| `taskmux report ...` | Internal. Called by agent hooks, not by people |

## Output

Rows are grouped by status under coloured headers with counts, like the reference picture.

```
▾ NEEDS YOU (2)
  1 auth-refactor    opus-5-6       api     work:2.0   ● permission prompt    4m
  2 fix-parser       gpt-5.2        parser  work:3.1   ● question             1m
▾ IDLE (2)
  3 landing-page     gpt-5.2-codex  web     work:4.0   ○ idle                12m
  4 release-notes    sonnet-5-6     docs    docs:0.0   ○ idle                 2h
▾ WORKING (1)
  5 docs-pass        sonnet-5-6     docs    -          ◐ working             30s
▾ UNKNOWN (1)
  6 pid-4120         -              lab     lab:1.0    ? status unknown        -

4 hidden (1 needs you)
```

- Group order: needs you, idle, working, unknown. Longest in that status first. Empty groups are left out.
- The time column is how long since the status last changed.
- `?` means an agent is running but its status is unknown. Never guess `idle`.
- The footer always says when a hidden session needs you.
- `--json` is flat and never coloured.

### Colour

| Part | Colour |
|---|---|
| Group header | Bold, in the group's colour, on a slightly lighter band |
| Needs you | Red |
| Idle | Blue |
| Working | Green |
| Unknown | Grey |
| Model | The colour of the agent running it, so you can pick out all Codex rows at a glance |
| Session name | Bright, the most readable thing in the row |
| Folder, pane | Dim |
| Time | Green, then yellow, then red as a session **needing you** waits longer (5 and 30 minutes). Dim elsewhere |
| Selected row | Full-width highlight |

- Colour is never the only signal: each status also has its own symbol and word.
- Truecolor with a 16-colour fallback. Honour `NO_COLOR`, and print plain text when output is piped.
- Colours can be changed under `colors` in `~/.taskmux.json`. A name or colour that is not known is an error, not ignored.

### Fitting the space

Drop columns in this order as width shrinks: pane, folder, reason, model (shortened to 8 columns, and left out only when the window is tiny). Status symbol, session name and time always stay. A left or right dock is about 40 columns, so it uses the narrow form; a top or bottom dock uses the full row.

## Keyboard interface

`ui`, `dock` and `pick` share one interface on the alternate screen, so your scrollback is untouched on exit.

| Key | Does |
|---|---|
| `↑` `↓` or `j` `k` | Move, skipping headers |
| `1`-`9` | Go straight to that row |
| `Enter` | Go to the selected agent |
| `n` | Go to the agent that has waited longest |
| `Tab` / `Shift+Tab` | Next / previous group |
| `Space` | Fold or unfold the group. Remembered |
| `/` | Filter as you type; `Esc` clears |
| `x` | Hide: this session, its folder, or its agent |
| `u` | Undo the last hide |
| `a` | Show or hide hidden sessions |
| `o` | Open the agent in this window; detach to come back to the list |
| `t` | Choose which psmux window `Enter` controls (watch window only) |
| `?` / `q` | Help / quit |

- The selection follows the session, not the row number, so a refresh never moves it onto a different agent. Row numbers stay fixed while a key is being handled.
- The mouse works too: click to select, double-click to go.
- Rows without a psmux pane can be selected, but `Enter` explains why it cannot go there.

## Layouts

### 1. Watch window

`taskmux ui` in its own terminal, inside or outside psmux. `Enter` switches your **main** psmux window to that agent's session, window and pane.

- It controls the most recently used psmux window, never its own. The footer names it, and `t` changes it.
- If psmux has no window open, `Enter` behaves like `o`.
- It does not bring the other terminal window to the front.

Checked on 3.4.0: switching another window's client from outside works with `select-window`, `select-pane`, then `switch-client -c <client> -t <session>`. The three calls took about 155 ms.

### 2. Dock

`taskmux dock` opens a small private psmux server with two panes: the list, and a normal psmux client attached to your real sessions. Choosing an agent switches that client. Agents are never moved.

```
┌ list ────────┬ chosen agent ───────────────────┐
│ NEEDS YOU 2  │                                 │
│ > auth-ref 4m│  live psmux client, showing     │
│   fix-pars 1m│  work:2.0                       │
│ IDLE 1       │                                 │
└──────────────┴─────────────────────────────────┘
```

- `Enter` shows the agent and moves the keyboard to it. `Right` shows it but stays in the list.
- `Alt+a` goes from the agent to the list. In the list it hides the list, so that the agent fills the window, and the next `Alt+a` shows it again. It is the only key the dock takes from your agents.
- The private server has no prefix key and no status bar, and ignores your psmux config, so your normal prefix goes to the real session.
- `Alt+Shift+arrow` moves the dock to another edge, and `e` to the next one. These work in the list only. `+`, `-` and dragging the border resize it. Edge and size are remembered.
- Closing the dock does not affect any agent.
- Agents redraw to fit the smaller space. When a session is also open in another window, psmux gives both the size of the one used last.
- It must be started outside psmux. If the terminal is closed or killed, the private server ends too.
- It opens with the agent that needs you most, or else the psmux session used last.

What psmux 3.4.0 needs special care for:

- It cannot run without a prefix key, so the private server gets `Ctrl+Alt+F12`.
- It ignores `split-window -b`, so the panes are swapped instead.
- `resize-pane -x 40` sets a weight, not 40 columns. The dock sets two weights that add up to a known total.
- `select-layout` can move the keyboard to the other pane.
- Hiding the list is a zoom of the other pane. `resize-pane -Z` does not move the keyboard, so that goes first. Selecting the list ends the zoom, and its size comes back.
- It drops empty arguments after `--`.

**Do not build this by moving panes.** In tests on 3.4.0, moving a pane with `join-pane` out of a session that was open in a window reported success, but the pane's process was gone afterwards (2 of 2). It survived when the session was not open (2 of 2). Losing a running agent is not acceptable.

### Quick switch from anywhere

For people who want neither layout, add to the psmux config:

```tmux
bind-key g display-popup -E -w 80% -h 60% "& 'C:/path/to/taskmux.exe' pick"
bind-key G run-shell "& 'C:/path/to/taskmux.exe' go --next"
```

`taskmux setup psmux` adds these, unless you already use those keys. A popup knows its session but not its server, so `pick` finds that through the process that started it. It cannot switch to an agent on another psmux server, and says so. Avoid popup titles and borders: psmux-agent-hatch reports that they make 3.4.0 ignore the command.

## How status is collected

Every source produces the same record: agent, session ID, status, reason, name, folder, PID, pane, time of last change. The table, sorting and hiding never need to know which agent a row came from.

Sources, most reliable first:

1. **Native:** the agent has a supported way to list its sessions. Claude Code only.
2. **Reported:** a hook or plugin in the agent runs `taskmux report`, which writes one small file per agent process under `~/.taskmux/sessions`. (Not `%LOCALAPPDATA%`: Windows gives programs started by some packaged apps a private copy of it.)
3. **Screen:** read the bottom of the pane with `psmux capture-pane` and match known prompts. Used only where hooks can't report something. Rows from this source are marked `~`, because a UI change can break it. See "Screen checks".
4. **Process only:** a known agent program is running in a pane. Shown as `?`. See below.

### Per agent

| Agent | Source | Busy | Waiting | Idle | Notes |
|---|---|---|---|---|---|
| Claude Code | Native | yes | yes, with reason | yes | `claude agents --json`; no setup |
| OpenCode | TUI plugin | `session.status` | permission and question/form events | `session.status`, `session.idle` | See below |
| Codex | Hooks | `UserPromptSubmit`, `PreModelRequest` | `PermissionRequest`, `PreToolUse` for `request_user_input` | `Stop`, `Interrupt`, `SubagentStop`, failed `PostModelRequest` | See below |
| Gemini CLI | Hooks + screen | `BeforeAgent`, `AfterTool` | `Notification` (`ToolPermission`) | `AfterAgent` | No hook when you refuse or press Esc |
| Copilot CLI | Hooks + screen | `userPromptSubmitted`, `postToolUse` | `notification` (`permission_prompt`, `elicitation_dialog`) | `agentStop` | Don't use `permissionRequest`: it also fires for actions that get auto-approved. Nor `preToolUse`: if that hook fails, the tool is blocked. No hook when you refuse or interrupt |
| pi | Extension | `ctx.isIdle()` | `ui_prompt_start` (extension prompts) | `ctx.isIdle()` | See below |
| Antigravity CLI | Hooks + screen | `PreInvocation` | `PreToolUse` for `ask_question`; permission prompts **screen only** | `Stop` | See below |
| Cursor CLI | Hooks + screen | `beforeSubmitPrompt` | **screen only** | `stop` | It has no hook for an open approval prompt |
| Grok, Kiro, Amp, Droid, Goose, Aider, Qwen and others | Process only | - | - | - | Not researched. Upgrade one at a time |

Event names come from each project's current docs. All have been run with a fake model, except Cursor and Antigravity, which need a sign-in.

### OpenCode

- Use a **TUI** plugin, not a server plugin. By default OpenCode 2 uses one background server for all sessions, so a server plugin cannot tell which pane a session belongs to. The TUI runs inside the pane.
- Versions 1 and 2 have different plugin APIs, but one plain JavaScript file can serve both: version 1 calls its `tui` function and version 2 its `setup`. Version 1 also needs an entry in `tui.json`; version 2 finds the file by itself. Your OpenCode config has the version 1 plugin package (1.19.2). Its types include `session.status`, `session.idle`, `permission.asked` and `question.asked`, plus a TUI event bus.
- Report only the session open in that TUI, and count a subagent's permission request against its parent session.

### Codex

Seen with 0.180.0:

- You must trust the hooks once in Codex, and again if they change.
- Hooks run in the background so they don't slow Codex down, and can finish out of order. Events are ordered by when Codex started each hook.
- `PostToolUse` is not used: one tool can finish while another one's prompt is still open.
- A failed turn has no `Stop`, only a failed `PostModelRequest`.
- Subagents ask under their parent's session ID, also after the parent has stopped, so each one's state is kept separately.
- Refusing a subagent's command runs no hook. The only sign is a `turn_aborted` line in Codex's session file, whose format is not promised to stay.
- Codex can run sessions in one shared server (`codex app-server`). Its hooks then have the pane variables of wherever the server was started, so they are ignored and the pane is found by folder, only when a single window fits. Codex started inside psmux did not start this server in our tests, but does connect to one that is running.
- There is no hook for the moment you approve, so a long command keeps saying "permission prompt" until it ends. The screen check covers this.

### pi

The extension asks `ctx.isIdle()` three times a second instead of following events, because the events differ between versions. 0.80.3 can briefly say idle during an automatic retry, and lacks `ui_prompt_start`. pi loads an extension again for every session, so the reporter is shared between them.

### Antigravity and Cursor

- Antigravity's hooks go in `~/.gemini/config/hooks.json`, as a set named `taskmux`, and Cursor's in `~/.cursor/hooks.json`. Both want JSON as an answer. `{}` means no opinion.
- For Antigravity's `PreToolUse` the answer is `{"decision":"allow"}`, which still leaves its normal permission checks in place. Older versions refuse the tool when the answer has no decision. The hook is only for `ask_question`, which runs nothing.
- Antigravity can run sessions in a shared server. Its hooks then do not run inside the pane, and their reports are ignored. This is off by default.
- The same Antigravity hooks may run in its desktop app. Reports that do not come from the terminal program are ignored.

### Screen checks

- Only for an agent that has reported, and only while its last report says working or waiting and is over 1.5 seconds old. A new report always replaces what was seen.
- Only the last 30 lines that are not empty count. If they show nothing known, such as a menu, nothing changes.
- The texts of Gemini and Copilot were seen on their screens. Those of Codex come from its published screen tests, and those of Cursor and Antigravity from the texts in their programs.

### Process only

- Only programs in psmux panes count, so desktop apps and background helpers never show up.
- Native agents are recognised by program name. Agents in node, bun or python are recognised by the script they run, never by later arguments. A program called just `agent.exe` is not matched, because several products use that name.
- `serve`, `mcp`, `app-server` and similar commands are not sessions.
- Each pane gives at most one row: the agent that started first. Others in that pane were started by it.
- The row goes away as soon as a better source lists the same pane.

## Session to pane

`TMUX_PANE`, `PSMUX_SESSION` and `TMUX` are set inside psmux panes (checked on 3.4.0). `taskmux report` inherits them, so a report carries its own location. `TMUX` also contains the `-L` server name, so agents on separate psmux servers can be located too.

Windows can also say which console host a process is attached to, and every pane has its own. That comes first for all agents. Parent processes alone are not enough: Git Bash starts npm launchers through a process that then exits, which breaks the chain.

Claude Code does not report its pane. If the console does not settle it, walk up from its PID to a `#{pane_pid}`, and otherwise use the `tmux` field in its session file (`session:@window.%pane`). Both were confirmed with a real session on 3.4.0. The process tree goes first because the field does not name the `-L` server.

## Hide rules

A session is hidden if any of these match:

1. Its session ID is hidden. This applies to that session only.
2. Its name matches a hidden glob.
3. Its folder is a hidden path or is inside one.
4. Its agent is hidden.
5. It is **idle** and has been for longer than the cutoff (default 12h).

The age cutoff never hides `waiting`, `busy` or `?`. Rules 1-4 hide any status. Rules live in one hand-editable file, `~/.taskmux.json`. Hiding never touches the session itself.

## Rules for `setup` and `report`

These touch other tools' config and run inside every agent, so they must be conservative.

- `setup` shows the exact change to each config file and asks before writing. It keeps a copy of the original in `~/.taskmux/setup`, keeps existing entries, and `--remove` takes out only its own entries.
- `report` never approves, denies or changes anything an agent does. It exits 0 even on failure, finishes fast, and prints only what that agent's hook format requires.
- Store status, IDs, folder and a short reason. Never store prompts, commands or tool output, although hooks receive them.
- Treat every hook field as untrusted: validate session IDs before using them in filenames, and strip control characters before printing.
- Write files atomically, since hooks can overlap.

## Failure cases

- **Agent crashes:** its last report stays behind. Record the agent's PID and start time, and drop the row once that process is gone.
- **Prompt approved, long command running:** hooks report nothing until the tool finishes, so the row can say `waiting` too long. The screen check corrects this.
- **Agent running but never reported:** show `?` and "not connected", and point to `taskmux setup`. If it is connected, say "no report yet"; if there is nothing to set up, "status unknown".
- **One source fails:** still show the others, with a warning line. Never let a failure look like "nothing running".
- **psmux not running:** show sessions with `-` as the pane.
- **Pane gone when you choose it:** say so, refresh, and leave the other window where it was.
- **Terminal closed or `taskmux` crashes:** always restore the normal screen.
- **Last-change time missing:** show `-` as the time and skip the age cutoff.

## Implementation

Go, single `.exe`, with Bubble Tea and Lip Gloss for the interface and colour. Go is already installed here. The list view is one component used by `ui`, `dock` and `pick`.

Report files are read twice a second, so those agents update almost at once. `claude agents --json` takes about 0.8s, so poll it every 3 seconds in the background and never block the keyboard on it.

One small adapter per agent, plus a plugin file each for OpenCode and pi. The other agents run `taskmux report <agent> <event>` as a hook.

agent-manager (Apache-2.0) has screen rules for 14 agents and psmux-agent-hatch (MIT) has working Codex and Antigravity hooks. Both are useful references; keep their licence notices if code is copied.

## Build order

1. **Done.** Record format, grouped colour table, hide rules, and Claude Code (native).
2. **Done.** `ui` with keyboard controls, plus `go` and the watch window.
3. **Done.** `report`, pane location, `setup`, and **OpenCode**. Tested in psmux with real OpenCode 1.19.2 and 2.6.7 and a fake model: working, permission prompt, question, a subagent's prompt, idle, quit. In these tests 1.19.2 itself often hung and used over 2 GB of memory, also without the plugin.
4. **Done.** **Codex**, through hooks. Tested in psmux with real Codex 0.180.0 and a fake model: working, permission prompt, question, refusal, failed turn, subagents, `/new`, `/compact`, crash, quit, `go`, and the shared server.
5. **Done.** `dock` on all four edges, and `pick`. Tested in psmux 3.4.0 with stand-in agents: every edge, resizing, dragging, agents on two servers, a session open in two windows, sessions ending, a killed terminal, and the popup keys.
6. **Done.** Process-only detection, so every other agent at least appears. Tested in psmux with real pi 0.80.3 and Claude Code, and with stand-ins for Gemini, Qwen, Goose and Codex started the way npm and native installs do. The other names come from published packages and installers and have not been run.
7. **Done.** pi, Copilot CLI, Gemini CLI. Tested in psmux with real pi 0.80.3, Copilot CLI 1.0.129 and Gemini CLI 0.74.1 and fake models: working, permission prompt, question (not pi), idle, a new session, quit, and removing the connection.
8. **Done.** Screen checks, then Cursor and Antigravity. The checks were tested with real Copilot and Gemini: approving, refusing and interrupting. Real Cursor CLI 2026.12.23 and Antigravity CLI 1.6.4 were only started up to their sign-in screens. Their hooks were run by stand-ins, through the same kind of shell. **Still to do:** one signed-in session of each.
9. **Done.** `doctor`, and colour settings.

## Done when

- For each connected agent, a real session in psmux goes busy, waiting, busy, idle in the table, with the right pane.
- Two agents of different kinds in one psmux window show as two correct rows.
- Killing an agent's process removes its row.
- `setup` followed by `setup --remove` leaves every config file as it was.
- From the watch window, one key press shows the right pane in the main psmux window.
- The dock works on all four edges, and closing it leaves every agent running.
- The table is readable with `NO_COLOR` set, and in a 40-column dock.
- `hide` survives a restart, and a hidden waiting session still shows in the footer.

## Later

psmux program status (OSC 7501): one standard any agent can report through. Per podmux's notes it does not work in psmux 3.4.0, the latest release. When it does, add it as another source.
