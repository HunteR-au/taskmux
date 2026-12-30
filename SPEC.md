# taskmux: agent status for psmux

2026-12-30. All steps of the build order are done. A worktree flow was added, and all its steps are done: the list shows branches, changes and worktrees; `new` starts work, `finish`, `drop` and `clean` end it. `new` copies the window of an agent on main, with rules for the programs in it, and `--fork` copies its conversation. `ui`, `dock` and `pick` have keys for all of it.

## Goal

One command that shows which coding agents need attention and where they are in psmux, whatever agent each pane runs, without the sessions you don't care about.

It is used in three ways: a quick printed table, a **watch window** on the side, or a **dock** that stays on one edge while the rest of the window shows the chosen agent.

**Not in v1:** typing to an agent from the list, a daemon.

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
| `taskmux go --next` | Switch to the agent that has waited longest, or else has been ready longest. Made for a psmux key |
| `taskmux new <branch>` | Branch, worktree, copied files, setup, and a psmux session with an agent and a shell, then switch to it. Options `--task`, `--fork`, `--agent`, `--from`, `--with-changes`, `--dry-run` |
| `taskmux finish [branch] [--pr]` | Merge it and remove the worktree, session and branch; or push it and open a pull request page |
| `taskmux drop [branch] [--yes]` | Remove it without merging, after listing what is lost |
| `taskmux clean [--yes]` | Offer to remove worktrees whose work is merged |
| `taskmux diff [branch\|name]` | Everything since the branch left its base, including uncommitted work and new files |
| `taskmux setup [agent]` / `setup --remove [agent]` | Connect or disconnect agents |
| `taskmux doctor` | Per agent: installed, connected, last report received. Also psmux, the settings, and what to do about problems |
| `taskmux setup --wsl <distro> [agent]` | The same in a distro of WSL |
| `taskmux report ...` | Internal. Called by agent hooks, not by people |
| `taskmux where` | Internal. Tells the helper in a distro of WSL which pane it was started from |
| `taskmux pane ...` | Internal. Runs in the panes that `new` makes |
| `taskmux cleanup ...` | Internal. Ends the session that `finish` was run in |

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

- Group order: needs you, ready, idle, working, unknown, no agent. Longest in that status first. Empty groups are left out.
- The time column is how long since the status last changed.
- `?` means an agent is running but its status is unknown. Never guess `idle`.
- The footer always says when a hidden session needs you.
- `--json` is flat and never coloured.

### Colour

| Part | Colour |
|---|---|
| Group header | Bold, in the group's colour, on a slightly lighter band |
| Needs you | Red |
| Ready | Yellow |
| Idle | Blue |
| Working | Green |
| Unknown, no agent | Grey |
| Model | The colour of the agent running it, so you can pick out all Codex rows at a glance |
| Session name | Bright, the most readable thing in the row |
| Branch | Pale blue |
| Lines added, deleted | Green, red |
| Folder, pane | Dim |
| Time | Green, then yellow, then red as a session **needing you** waits longer (5 and 30 minutes). Dim elsewhere |
| Selected row | Full-width highlight |

- Colour is never the only signal: each status also has its own symbol and word.
- Truecolor with a 16-colour fallback. Honour `NO_COLOR`, and print plain text when output is piped.
- Colours can be changed under `colors` in `~/.taskmux.json`. A name or colour that is not known is an error, not ignored.

### Fitting the space

Drop columns in this order as width shrinks: pane, folder, changes, branch, reason, model (shortened to 8 columns, and left out only when the window is tiny). Status symbol, session name and time always stay. A left or right dock is about 40 columns, so it uses the narrow form; a top or bottom dock uses the full row. Columns stop at 140, so that the time stays near the name; in the interface, group bars and the highlight of the selected row go on to the edge. Branch and changes are left out when no row has any.

## Keyboard interface

`ui`, `dock` and `pick` share one interface on the alternate screen, so your scrollback is untouched on exit.

Programs such as psmux can leave a console in a mode where `Enter` does not end a line. So taskmux puts back the input mode it found, and turns line input on whenever it asks something.

| Key | Does |
|---|---|
| `↑` `↓` or `j` `k` | Move, skipping headers |
| `1`-`9` | Go straight to that row |
| `Enter` | Go to the selected agent |
| `n` | Go to the agent that has waited longest, or else has been ready longest |
| `d` | Show what changed. In the dock the list takes the whole window meanwhile |
| `v` | Open the checkout in the editor from the settings: helix or vim in place of the list or in a psmux window of that session, VS Code in its own window |
| `w` | New work: a form for the branch, the task, `--fork` and `--with-changes` |
| `f` | Finish the selected worktree: `m` merges, `p` opens a pull request |
| `D` | Drop the selected worktree, after a question |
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
- `f` and `D` run `taskmux finish` and `taskmux drop` in place of the list, on an empty screen, so every check and question is the same. They are separate processes, because the one that finishes work has to end before its own session can.
- `w` does the work of `taskmux new` in the same process, because the new pane is needed to go to it. It copies the window that the form named, or stops when that agent is gone.
- `v` starts the editor in the folder and gives it `.`. VS Code is started as `Code.exe` with its `cli.js`, as its `.cmd` file would, so a folder name never goes through cmd.exe. For a checkout in a distro of WSL it gets `--folder-uri vscode-remote://wsl+<distro>/<path>`, and helix and vim run as `wsl.exe -d <distro> --cd <path> --shell-type login -- hx .`. Whether one is open there already is known from the distro's snapshot. VS Code is started without the variables of psmux and Claude Code. A new psmux window runs the editor itself, without a shell, so it closes with it.
- An editor in a session that `finish` or `clean` would end stops them; `drop` lists it. Any `hx` or `vim` in a pane counts, also one that git has started for a message.
- When the picker's popup belongs to the session that ends, Windows gives it 5 seconds to close, and it holds the folder until then. So the helper waits up to 10.
- The mouse works too: click to select, double-click to go.
- Rows without a psmux pane can be selected, but `Enter` explains why it cannot go there.

## Layouts

### 1. Watch window

`taskmux ui` in its own terminal, inside or outside psmux. `Enter` switches your **main** psmux window to that agent's session, window and pane.

- It controls the most recently used psmux window, never its own. The footer names it, and `t` changes it.
- If psmux has no window open, `Enter` behaves like `o`.
- It does not bring the other terminal window to the front.

Checked on 3.4.0: switching another window's client from outside works with `select-window`, `select-pane`, then `switch-client -c <client> -t <session>`. The three calls took about 155 ms.

Every session has a server process of its own, and only the one that has the client can switch it. psmux sends `switch-client` to the newest session, so after a detached session was made it did nothing, without an error, until the next key press. `TMUX` with the port of the client's session, and no `-L`, sends it to the right one. That session changes with every switch, so taskmux asks for it again each time instead of using the last refresh, checks that the window really switched, and tries once more if not. When you choose agents quickly, the last one wins.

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

## Git

**Branches and worktrees** are read from the files in `.git` (`HEAD`, `commondir`, `worktrees/*/gitdir`) at every refresh, without starting git. This also finds worktrees that Claude Code or you made. Repos are found through the folders of sessions and panes, and through `projects` in the settings.

**Counts** come from git in the background: at most four at a time, every 10 seconds per checkout, or 20 times as long as the last count took. Git runs with `GIT_OPTIONAL_LOCKS=0`, so it never blocks an agent's own git commands, and without external diff programs.

**The base** is the first of these that exists, and the comparison starts at the nearest merge base with it or with its version on `origin`, because a local main is often behind:

1. `branch.<name>.taskmuxbase` in git config, if that branch still exists
2. the default branch of `origin`
3. `main` or `master`
4. the branch of the main checkout

**`diff`** makes a temporary copy of git's index and adds the new files to it, so they show up without changing the real index. In the interface it stops `less` from closing at once after a short diff.

**Ready** is idle, plus: it has worked since it started, it is in a psmux pane, and you have not looked since it stopped. Looking is going to it with `taskmux`, or using a psmux client that shows its pane; for Esc, up to 2 seconds before it stopped counts too. psmux only notes keys, not that you watch, so an agent that finishes in front of you is ready until you press one. Nothing that finished before `taskmux` first kept track is ready, and nothing older than 30 days.

Whether it has worked comes from `promptedAt` in Claude Code's session file, or, in versions without it, from a status change more than 5 seconds after the start. For other agents it is kept with their reports.

## Starting work

`new` checks everything first and changes nothing until it knows the branch, folder, agent and session name are free. Then:

1. **Worktree.** `git worktree add`, from the commit in the main checkout or `--from`. The branch it came from is kept in `branch.<name>.taskmuxbase`, which git deletes with the branch.
2. **Changes,** with `--with-changes`: `git stash push --include-untracked`, then `git stash apply --index` in the worktree. The stash is dropped only once the session runs.
3. **Files.** `copy` patterns and `.worktreeinclude` go to `git ls-files --others --ignored`. Only regular files are copied, never through a link that leaves the repo, and nothing is overwritten.
4. **Session,** named `<repo>-<branch>`: a copy of a window, or the agent in one window and a shell in a second.

If a step fails, the ones before it are undone in reverse order.

- **`taskmux pane`** runs in each pane: the setup or the program first, then a shell. Its instructions are one base64 argument, so quotes and line breaks in a task survive every shell, and nothing is written to disk. Other programs of the same user can see the task in the process list, as with any command line.
- **Tasks and scripts.** npm's `.cmd` launchers go through `cmd.exe`, which changes quotes, `%` and line breaks. So `taskmux` reads the script's path from the launcher and starts node itself. When it cannot, `--task` is refused.
- **Ctrl+C.** Go's `signal.Ignore` does not work on Windows; the signal has to be received.
- **Environment.** The variables that Claude Code sets for its own commands are left out, and so is an active `.venv`. Otherwise an agent started from Claude Code would take itself for part of that session.
- **The spare server.** psmux keeps one ready, started in the folder of the first session, and it holds that folder after the session has ended. `new` starts its sessions with `PSMUX_NO_WARM=1`.
- **Deleting.** Never `git worktree remove` on an existing folder: with git 2.33 on Windows it follows junctions and empties what they point to. `taskmux` renames the folder first, which fails as a whole when a program uses it, and deletes it after that.

Tested in psmux 3.4.0 with a stand-in agent: a task with quotes and line breaks, setup that works and fails, moved changes, Ctrl+C in the agent and the shell, and folders being free after the session. Real Claude Code 2.1.270 was started without a task.

## Copying a window

- **Which one:** a window with an agent whose folder is in the main checkout, and that `new` can start. First the window it runs in, then the one on screen in the session that was used last.
- **Layout:** as many panes, split one by one with the `tiled` layout in between to make room, then `select-layout` with the original's `#{window_layout}`. A zoomed window reports next to no room for its other panes, so then the structure stays and the sizes become even.
- **Programs** are found by console, because Git Bash loses parent processes. The one that counts is the first in the pane that is not a shell waiting for commands. A shell with a script, such as npm's in Git Bash, is a program.
- **Starting them again:** the same .exe with the same arguments, after editing. A script of Git's shell is started through `bash.exe -lc`, which finds Git's other programs. With `venv`, that folder comes first, and `py` or `python3.12` becomes `python.exe`: an environment has no other name for it, and `py -3.12` would run the Python outside it. Programs from the Windows store cannot be started by the path they run from, so those are looked up on PATH.
- **Folder:** the one psmux reports. For `py` that is `C:\Windows`, where the launcher goes, so there it is the folder of the Python that it started, read from that process.
- **Commands from the settings** run in psmux's default shell, whatever shell the pane has.
- **Setup** runs in the first plain shell of the copy, or else in a window of its own. The panes that wait for it look for a named Windows event, so nothing is written to disk; when the setup pane is closed, they stop waiting.
- **Ports:** ten per worktree between 20000 and 29999, kept in `branch.<name>.taskmuxport`. Skipped when another worktree of the repo has them, when something listens on one, or when Windows keeps it for itself.
- **PowerShell:** psmux follows `cd` there through a hook that it adds to the shells it starts itself. `taskmux pane` adds the same.

Tested in psmux 3.4.0 with a stand-in agent, real npm in Git Bash, a Python server in a `.venv`, PowerShell, an uneven and a zoomed window, and setup that fails. Again with PowerShell as psmux's shell and `py` as the only Python on PATH.

## Forking a conversation

| Agent | Command, in the worktree |
|---|---|
| Claude Code | `claude --resume <id> --fork-session` |
| Codex | `codex fork -C . <id>`; without `-C` it asks which folder to use |
| pi | `pi --fork <id>` |

- The conversation is the one in the copied window. No such window, another `--agent`, an unknown conversation or one without a prompt yet is refused before anything is made.
- Claude and pi find a conversation by its id from any folder, and save the copy under a new id in the new folder's history.
- The task starts with a note that names the worktree and the main checkout, and says when uncommitted changes were left behind.

Tested with pi 0.80.3 in psmux, with a local stand-in for the model. Claude Code 2.1.270 opened the copy from another folder, but its sign-in had expired, so it did not answer. Codex is from its source only.

## Finishing work

The order is: check, merge, move windows to another session, end the session, check again, rename the folder, delete it, delete the branch.

- **What belongs to a worktree:** the psmux session that `new` made for it (`branch.<name>.taskmuxsession`), and every session with all its panes in the folder. Any other pane in the folder blocks the removal, so a session that only visits it is never ended.
- **Never removed:** the main checkout, a locked worktree, one with submodules, and one with another worktree inside. Also nothing at all when psmux or Claude Code could not be asked what is open.
- **Merge:** in whichever checkout has the base open, with `--no-ff --commit --no-squash`, so git settings cannot change that. After a conflict or a refusing hook, `git merge --abort`. Before anything is removed, the commit must really be in the base.
- **Second check:** the commit and the list of uncommitted files must be the same as when you ran the command. Otherwise everything stays, because an agent can write something at the last moment. `bash.exe.stackdump` does not count; Git Bash leaves it when psmux ends it.
- **From inside:** psmux ends everything below its panes, so a helper does the work. It is only safe once the `taskmux` that started it has ended, and it waits for that. It has no window, so its problems go to `~/.taskmux/last-cleanup-problem.txt`, which the list and `doctor` show.

- **Pull request:** `finish --pr` pushes to `branch.<name>.pushRemote`, `remote.pushDefault` or `origin`, and makes the page from the address of that remote. For github.com it is `/compare/<base>...<branch>?expand=1` in the repo of `origin`. For gitlab.com and the hosts under `gitlab` in the settings it is `/-/merge_requests/new` in the project that was pushed to, with `merge_request[source_branch]` and `merge_request[target_branch]`; the target project of a fork needs its number, so that is left to GitLab. The pages are at the `url` of the settings, or else where an http remote is, or else at `https://<host>`. A name or token in the address is never put in the page.

**Already merged** means one of these, for the base or its version on `origin`:

1. The commit is in it. A branch that nobody committed on looks the same, so its reflog and the base's own line of commits tell the two apart.
2. `git cherry` finds every commit there as another one, and there are no merge commits, which it does not mention.
3. `git cherry` finds one commit with all the changes together, made with `git commit-tree`.

A branch that was only deleted on `origin` proves nothing. `clean` offers it with the commits that would be lost.

Tested in psmux 3.4.0 with a throwaway repo and a stand-in agent: finishing from inside and outside the session, conflicts, dropping, a folder in use, pushing to a local remote, and a squashed branch. Not tested: a push to GitHub or a GitLab and the page it opens, and a real agent in the session.

## Session to pane

`TMUX_PANE`, `PSMUX_SESSION` and `TMUX` are set inside psmux panes (checked on 3.4.0). `taskmux report` inherits them, so a report carries its own location. `TMUX` also contains the `-L` server name, so agents on separate psmux servers can be located too.

Windows can also say which console host a process is attached to, and every pane has its own. That comes first for all agents. Parent processes alone are not enough: Git Bash starts npm launchers through a process that then exits, which breaks the chain.

Claude Code does not report its pane. If the console does not settle it, walk up from its PID to a `#{pane_pid}`, and otherwise use the `tmux` field in its session file (`session:@window.%pane`). Both were confirmed with a real session on 3.4.0. The process tree goes first because the field does not name the `-L` server.

## WSL

An agent in a distro of WSL is a Linux program. Windows sees only the `wsl.exe` of its pane, the distro numbers its processes by itself, and it has its own names for folders. So a Linux build of `taskmux`, the **helper**, runs in the distro and tells `taskmux.exe` what it needs. Only WSL 2 is supported.

Checked on WSL 3.0.5 with psmux 3.4.0 and Ubuntu:

- psmux reports the folder that `wsl.exe` was started in, and does not follow `cd` in the distro.
- The pane variables (`TMUX`, `TMUX_PANE`, `PSMUX_SESSION`) do not reach the distro.
- A program of Windows that is started from the distro gets a console of its own, but it is a child of the pane's `wsl.exe` and has the pane variables. That also holds when it is started through the socket of another shell (`WSL_INTEROP=/run/WSL/<pid>_interop`), which takes about 70 ms.
- Windows renames and removes a folder while programs of Linux are in it, on a drive and in the distro alike.

### The helper

| Command | Does |
|---|---|
| `taskmux report ...` | The same hooks and plugins as on Windows. The agent is found in `/proc`, and the record goes to a folder of Windows, `~/.taskmux/wsl/<distro>/sessions`, so `taskmux.exe` reads it without starting anything |
| `taskmux setup ...` | Connects the agents of that distro, in its home folder |
| `taskmux snapshot` | Prints every process with its start, command line, folder, terminal and psmux pane, and what Claude Code there says about its sessions |
| `taskmux host` | Internal. `taskmux.exe` says where it and its data folder are; the helper asks `wslpath` for the distro's names of them |
| anything else | Handed to `taskmux.exe`, which is the only one that talks to psmux |

- **The pane of a process** is asked from Windows: the helper goes up to the process of WSL that has a socket for starting Windows programs, and starts `taskmux.exe where` through it. The answer is kept in `/tmp` for as long as that process lives.
- **Which distro a pane shows** comes from the command line of the first `wsl.exe` in it: `-d <name>`, or else the default distro.
- **A session** is known by its distro and its PID together. Its folder is turned into the name that Windows has for it: a drive for what is mounted from Windows, `\\wsl.localhost\<distro>\...` for the rest. Only that share is ever named, with a distro that WSL lists.
- **Whether a reporting agent still runs** is known from the last snapshot. A record that is newer than that is kept until the next one.
- **Claude Code** is asked by the helper, and only while a process called `claude` runs, with that program: the helper is not started by a shell that knows where it is installed.

### Looking at distros

- Nothing is asked unless a `wsl.exe` or one of WSL's own processes runs. Then `wsl --list --verbose` says which distros run, and only those are asked, at the same time, once per refresh. A stopped distro is never started, and its share is never read.
- The distros that Docker Desktop keeps for itself are left alone.
- A pane whose distro did not answer makes the refresh incomplete, so `finish`, `drop` and `clean` refuse.

### Installing the helper

- `build.ps1` builds the helper for x64 and ARM64 and puts both into `taskmux.exe`. A plain `go build` looks for `taskmux-linux-amd64` beside the .exe instead.
- The first time a pane shows a distro, `taskmux.exe` pipes the helper into `~/.local/share/taskmux/taskmux` there, checks that it arrived whole, and renames it into place, so a hook that runs right now keeps the file it has. Hooks name that one path, so an update needs no new `setup`.
- Each snapshot names the build that answered. Another build is replaced when this `taskmux.exe` is the newer file, so two of them do not replace each other's for ever.
- `"wsl": {"install": false}` in the settings turns this off, and `"distros": [...]` limits it.

### Git

- **Whose git runs** is read from the paths, with nothing kept: a checkout on a distro's share belongs to that distro, and so does a worktree on a drive whose `.git` file names a Linux path. Everything else is for Windows git. `taskmux new` also notes the distro in the worktree's git folder, as `taskmux-distro`; without that note any running distro is used.
- The distro's git is run as `wsl.exe -d <distro> ... -e git -C <path>`. `-C` is always given, because `wsl.exe --cd` with a folder that is not there prints an error and runs the command elsewhere. Only variables that are set are named in `WSLENV`: one that is named but not set arrives empty, and an empty `GIT_INDEX_FILE` makes every file look deleted.
- Paths that git wrote in `.git` files are turned into the names of Windows. `git.Find` remembers for 30 seconds where a folder on a share belongs, and never looks at the share of a stopped distro.
- A worktree for both sides needs `git worktree add --relative-paths`, and git 2.48 on both, because it sets an extension that an older git refuses the whole repo for. Otherwise the side that will use it makes it.
- **Starting an agent in a distro:** `wsl.exe -d <distro> --cd ~ -e .local/share/taskmux/taskmux pane <base64>`. The helper goes to the folder itself and stops when it is not there, runs the agent through the user's login shell as `exec "$@"`, and then a login shell. `new` refuses when the helper there is of another build: an older one would hand `pane` to `taskmux.exe`, and start the agent on Windows.
- Push and fetch go through a login shell, so the user's keys and helpers are found.

### Worktrees

Before `finish`, `drop` or `clean` removes a folder, the snapshots are searched for programs in it. One in a psmux session that ends anyway is fine, and vim or helix there counts as an open editor. Any other blocks. A running distro without the helper is asked for the folders of its programs with a plain `sh`.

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
