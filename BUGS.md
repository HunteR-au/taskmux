# Known bugs

Found by a code audit on 2026-12-30, at commit `060b497`. The audit found 53. Of those, 44 have been fixed and one turned out not to be a bug; both are listed at the end. The 8 below are open: each needs psmux or the agent itself to confirm.

**Checked** is **no** for the ones that were only reported by one reviewer, and **partly** where one part is confirmed and another needs a program that was not run.

Some depend on how another program behaves (psmux, git, an agent). Those say so.

Line numbers are for commit `060b497`, before the fixes.

## Finishing work and git

### B12. Ending a session by name may end another one

- **Where:** [internal/worktree/cleanup.go:384](internal/worktree/cleanup.go), also [internal/worktree/worktree.go:859](internal/worktree/worktree.go)
- **Problem:** in tmux, `kill-session -t name` falls back to matching the start of a name when no session has exactly that name. The check that it exists is a separate call just before.
- **Scenario:** session `repo-fix` ends by itself between the check and the kill, while `repo-fix-2` exists.
- **Depends on:** psmux matching names the way tmux does, which was not verified.
- **Checked:** no

## Starting work

### B20. A copied pane can get a shell that cannot be started

- **Where:** [internal/worktree/programs.go:75](internal/worktree/programs.go) (`file`), with `ShellIn` at `:123`
- **Problem:** for PowerShell from the Windows store, the shell's path is under `C:\Program Files\WindowsApps`. The code guards against that path for programs, but not for the shell.
- **Scenario:** the copied window's pane runs store PowerShell started as `pwsh`. If Windows refuses that path, the new pane closes as soon as its program ends.
- **Depends on:** how psmux records the shell, and on Windows refusing the path. Neither was verified.
- **Checked:** no

## Agent status

### B28. Antigravity's "question" may stay after it is answered

- **Where:** [internal/agent/report/hooks.go:105](internal/agent/report/hooks.go)
- **Problem:** only `PreInvocation` or `Stop` clears it, and there is no screen rule for it.
- **Depends on:** when Antigravity sends `PreInvocation`. SPEC.md says this agent was not run signed in.
- **Checked:** no

### B29. A Codex `SessionEnd` from a subagent removes the session's record

- **Where:** [internal/agent/report/codex.go:164](internal/agent/report/codex.go)
- **Problem:** the record is deleted without looking at who sent the event, unlike the other agents' hooks.
- **Depends on:** Codex sending `SessionEnd` with a subagent's ID, which was not verified.
- **Checked:** no

## Setup, settings and plugins

### B40. `/reload` in pi keeps the old place of `taskmux.exe`

- **Where:** [internal/agent/connect/plugins/pi.js:31](internal/agent/connect/plugins/pi.js)
- **Problem:** the reporter is made once and kept for as long as pi runs, with the old path in it.
- **Scenario:** move `taskmux.exe`, run `taskmux setup pi`, and type `/reload` as setup says. Nothing is reported until pi is restarted.
- **Checked:** no

### B42. OpenCode shows as connected when its entry is missing

- **Where:** [internal/agent/connect/setup.go:202](internal/agent/connect/setup.go) (`opencodeStatus`)
- **Problem:** only `tui.js` is checked, not the entry in `tui.json` that OpenCode 1 needs.
- **Scenario:** the entry was removed by hand. `taskmux setup` and `doctor` say "connected", and doctor's advice is to restart OpenCode, not to run setup.
- **Also:** after an upgrade from OpenCode 1 to 2, the old entry stays in `tui.json` (`setup.go:384`). Whether the plugin is then loaded twice was not verified.
- **Checked:** partly: the first part by reading the code again; whether OpenCode loads the plugin twice needs OpenCode
- **Not fixed yet:** telling that the entry is needed means knowing OpenCode's version, and the status is asked at every refresh. Running `opencode --version` that often is too slow, so this needs another way to tell.

### B46. Two questions at once in pi are counted as one

- **Where:** [internal/agent/connect/plugins/pi.js:38](internal/agent/connect/plugins/pi.js)
- **Scenario:** two dialogs are open. When the first closes, pi is reported as idle or working while the other is still open.
- **Depends on:** pi allowing two dialogs at once.
- **Checked:** no

### B47. Setup fails when `--version` prints no version number

- **Where:** [internal/agent/connect/setup.go:186](internal/agent/connect/setup.go) (`programVersion`)
- **Scenario:** for pi, Gemini, Copilot, Cursor and Antigravity the version is not used. Still, a version that is printed to the error output, or in another form, makes setup fail with `--version printed ""`.
- **Checked:** no

## Fixed

Fixed after the audit, each with a test unless it says otherwise. Some fixes have a limit, which is given.

| Bug | What was wrong | What changed |
|---|---|---|
| B01 | A change that the base took and then reverted counted as landed, so `finish` and `clean` removed the branch. | `Landed` now also checks that the branch's changes would not apply to the base again. Limit: when the base reverted them and then changed the same lines, they still count as landed. |
| B02 | `finish` ended a busy agent that worked outside the worktree's folder, in the session recorded for it. | Every agent in a session that ends is checked, and `drop` lists it. |
| B04 | A Codex hook could make taskmux open a path on another computer at every refresh. | Only a file on a drive of this computer is kept, at most 1024 characters, and the path is checked again when the record is read. |
| B05 | A hung `claude` behind a `.cmd` file stopped the list from refreshing. | Every quiet command gives up 2 seconds after its time limit or its end. Tested with `cmd` and `ping`, not with a real hung `claude`. |
| B06 | The hide question acted on the row selected at the second key. | It remembers the session that `x` was pressed on, and names it. |
| B07 | Saving the settings removed keys that taskmux does not know. | Unknown keys at the top level are kept, after the known ones. Limit: unknown keys inside `projects`, `rules`, `dock` and the like are still removed. |
| B08 | Ctrl+C in the diff pager and the dock ended taskmux. | They take the signal the way panes do. No test: it needs a real console. |
| B09 | A failed `taskmux new` removed the worktree or session that another run had just made. | The undo only removes what this run made, and leaves a branch that is open somewhere. |
| B15 | `{branch}` and `{root}` went unquoted into commands from the settings. | A branch whose name a shell would act on is refused when a command uses one of them. It is not quoted, because the shells differ. |
| B16 | Dropping a stash by its place could drop one that an agent had just pushed. | The place is checked again right before the drop, and the stash stays if it moved. Limit: a few milliseconds are left between the check and the drop. |
| B17 | A port in use on IPv6 only counted as free. | `[::1]` is tried too. |
| B18 | `--fork` found no conversation when the agent's folder had `[` in its path. | The folder is no longer read as a pattern. |
| B23 | A Codex row stayed on "working" after Esc when a subagent had been busy. | An interrupt of the main agent also clears its subagents. |
| B24 | After a status that was seen on screen, the next report kept the old time. | The time now counts from what the list showed. |
| B25 | After `/new` or a resume in Codex, the row showed the session that was left. | The record keeps when the session was last opened (`opened_at`), and that counts like a prompt. |
| B26 | A short ID could be cut in the middle of a character. | It is cut by characters. |
| B36 | An empty `tui.json` blocked setup and remove for OpenCode. | An empty file has nothing to remove. |
| B37 | Agent names such as `kiro` and `qoder` were refused in the settings. | An agent's name finds its program. Program names such as `kiro-cli` are still accepted, as before. |
| B38 | Setup replaced a hooks event that was not a list. | Setup stops with an error and changes nothing. This one was confirmed while the others were fixed. |
| B48 | A message or warning hid that a hidden session needs you. | The count comes first on that line whenever a hidden session needs you. |
| B49 | The dock's first view was not tried again after it failed. | It is tried again at the next refresh. No test: it needs psmux. |
| B50 | `+` at the size limit lowered the size that was asked for. | At the limit `+` does nothing, and the size that was asked for stays. No test: it needs psmux. |
| B51 | psmux session names were printed as they are. | They are cleaned where they are shown: the pane column, the footer and the messages of finish and drop. The address that psmux gets is unchanged. |
| B03 | `clean` decided from what was open before its questions. | Before each removal it looks again: the worktree must be as it was, and nothing in it may be busy. What is open is read again when the answer took more than 3 seconds. `drop` is unchanged, since it ends busy agents anyway. |
| B10 | A repo of its own inside the worktree, committed as a link, was deleted with it. | Such a worktree is never removed, like one with submodules. |
| B11 | Edits to files marked `skip-worktree` or `assume-unchanged` were not seen. | Those files are compared with what is committed, and count as changed when they differ. |
| B13 | One file that had just gone made the whole diff fail. | Files that are no longer there are left out. |
| B14 | The cleanup helper skipped its wait when the start time of its parent was unknown. | Then it waits until the parent has ended. |
| B19 | A failed `new` on a branch that existed left its port and session in git's settings. | The settings are put back as they were. |
| B21 | `--with-changes` failed with git's own error when worktrees are inside the main checkout. | It says so before anything is made, and what to do: let git ignore that folder. |
| B22 | An MSYS2 bash was taken for Git's, and the `bash.exe` on PATH was used. | Git's `bin\bash.exe` is only used when it is there. |
| B27 | A status seen on screen could replace a newer report with the same status. | Any report since the look counts, not only one that changed the status. |
| B30 | A session you were looking at could show as ready for a moment. | The quick refresh no longer makes a session ready; the full look, which knows your last key presses, does. Ready can show up to 3 seconds later. |
| B31 | A reused process number could point to the wrong pane. | A parent that started after its child is not followed. |
| B33 | A report from an agent named `codex-12` could take the file of a Codex session. | Agent names that start with `codex-` are refused. |
| B34 | `codex -m gpt-5 mcp` and `opencode --port 4096 serve` were listed as sessions. | The word after an option can be its value, so the search goes on past it. Limit: `codex "serve"` as a prompt is still hidden. |
| B35 | Unfinished files of reports were never removed. | Those older than a minute are removed when the reports are read. |
| B39 | Saving through a link replaced the link with a plain file. | What the link points to is replaced. Limit: special permissions and the hidden attribute of a file are still not kept. |
| B41 | Remove left an empty file, and the note of the setup, when the file had changed since. | A file that setup made, and that holds nothing of yours, is deleted; the note goes also when nothing else was left to undo. Limit: an empty `"hooks": {}` that setup added to a file of yours stays. |
| B43 | A file that starts with a byte order mark was refused. | The settings and the agents' config files are read with one. An agent's file keeps its mark; `~/.taskmux.json` is written without it. |
| B44 | Two saves of the settings at once lost one. | Saves take turns. In the test, 20 at once all count. |
| B45 | A plugin stopped reporting when one `taskmux report` hung. | The report is ended after 5 seconds and tried again later. No test: the plugins' tests do not cover a hang. |
| B52 | The footer said "(chosen)" for a window on another psmux server. | It only names the chosen window when it is on the session's server. |
| B53 | Sessions were changed while background work read them. | Background work gets a copy. No test: the race detector needs a C compiler, which is not installed here. |

## Not a bug

| Bug | What was reported | What the test showed |
|---|---|---|
| B32 | `ProcessFolder` would give the start folder of a 32-bit program, not its current one. | A 32-bit `cmd.exe` that was started in one folder and went to `C:\Windows` was reported in `C:\Windows`, the same as a 64-bit one. |
