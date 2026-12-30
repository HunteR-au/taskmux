# Known bugs

Found by a code audit on 2026-12-30, at commit `060b497`. The audit found 53; the 23 that were checked have been fixed and are listed at the end. The 30 below are open. They come from reading the code: nothing was run to confirm them, and none was read a second time.

Some depend on how another program behaves (psmux, git, an agent). Those say so.

Line numbers are for commit `060b497`, before the fixes.

## Fix first

This one can end an agent in the middle of its work.

### B03. clean and drop decide from an old snapshot

- **Where:** [internal/worktree/finish.go:342](internal/worktree/finish.go) (`RunClean`) and `:253` (`RunDrop`)
- **Problem:** what is open is read once, before the questions. When the job runs it checks the commit and the changed files again, but not the agents or panes.
- **Scenario:** `clean` offers several worktrees and you take a few minutes to answer. In another window you give the agent in one of them a new prompt. When you confirm that one, its session is ended mid-turn. If the agent had not yet changed a file, the folder and branch go too. The same gap exists between `drop`'s listing and your "y".

## Finishing work and git

### B10. An inner repo is not seen as a submodule

- **Where:** [internal/worktree/cleanup.go:71](internal/worktree/cleanup.go)
- **Problem:** the guard looks only at `<gitdir>/modules`. A repo that keeps its own `.git` folder in place leaves that empty.
- **Scenario:** such an inner repo is clean and committed as a gitlink. `finish` or `clean` deletes the folder, with the inner repo's history and any commits not pushed from it. SPEC.md says a worktree with submodules is never removed.

### B11. Files that git is told to skip are not seen as changed

- **Where:** [internal/worktree/cleanup.go:186](internal/worktree/cleanup.go) (`changedFiles`)
- **Scenario:** a tracked file is marked with `git update-index --skip-worktree` or `--assume-unchanged` and edited. `finish` and `clean` go ahead, `drop` does not list it, and the edits are deleted with the folder.

### B12. Ending a session by name may end another one

- **Where:** [internal/worktree/cleanup.go:384](internal/worktree/cleanup.go), also [internal/worktree/worktree.go:859](internal/worktree/worktree.go)
- **Problem:** in tmux, `kill-session -t name` falls back to matching the start of a name when no session has exactly that name. The check that it exists is a separate call just before.
- **Scenario:** session `repo-fix` ends by itself between the check and the kill, while `repo-fix-2` exists.
- **Depends on:** psmux matching names the way tmux does, which was not verified.

### B13. One file that disappears makes the whole diff fail

- **Where:** [internal/git/git.go:404](internal/git/git.go) (`IndexWith`)
- **Scenario:** an agent deletes or renames a new file between listing the files and adding them to the index copy. `taskmux diff` and the `d` key show "git add: pathspec ... did not match" in place of a diff.

### B14. The cleanup helper can skip its wait

- **Where:** [internal/worktree/cleanup.go:240](internal/worktree/cleanup.go), with `waitForParent` at `:279`
- **Problem:** an error from reading the process's own start time is dropped, so the value is 0 and the wait ends at once.
- **Scenario:** the helper ends the session while it is still tied to the pane's processes, and psmux ends the helper mid-job. The sessions are gone and the worktree stays. Nothing is lost.

## Starting work

### B19. A failed `new` on a branch that existed leaves settings behind

- **Where:** [internal/worktree/worktree.go:612](internal/worktree/worktree.go)
- **Problem:** `branch.<name>.taskmuxport`, `.taskmuxsession` and `.taskmuxbase` are only removed when the branch is deleted, and that only happens when taskmux made the branch.
- **Scenario:** `taskmux new existing-branch`, and starting the session fails. `taskmuxsession` still names a session that does not exist. Later, any session with that name is taken to belong to the worktree.

### B20. A copied pane can get a shell that cannot be started

- **Where:** [internal/worktree/programs.go:75](internal/worktree/programs.go) (`file`), with `ShellIn` at `:123`
- **Problem:** for PowerShell from the Windows store, the shell's path is under `C:\Program Files\WindowsApps`. The code guards against that path for programs, but not for the shell.
- **Scenario:** the copied window's pane runs store PowerShell started as `pwsh`. If Windows refuses that path, the new pane closes as soon as its program ends.
- **Depends on:** how psmux records the shell, and on Windows refusing the path. Neither was verified.

### B21. `--with-changes` may stash the new worktree itself

- **Where:** [internal/worktree/worktree.go:319](internal/worktree/worktree.go), with `:662`
- **Scenario:** `worktrees` is a folder inside the main checkout that git does not ignore, and this is the first worktree there. The check for repos inside the checkout runs before the worktree exists. Then `git stash push --include-untracked` runs with the new worktree in it.
- **Depends on:** what git does with it, which was not verified.

### B22. The wrong bash can be chosen for a script

- **Where:** [internal/worktree/programs.go:332](internal/worktree/programs.go) (`gitBash`)
- **Problem:** for any bash under `\usr\bin` it returns `<prefix>\bin\bash.exe` without checking that the file exists.
- **Scenario:** a script runs in MSYS2's `C:\msys64\usr\bin\bash.exe`. `C:\msys64\bin\bash.exe` does not exist, so `bash.exe` from PATH is used, which can be the one of WSL.

## Agent status

### B27. A screen note can replace a newer Codex report

- **Where:** [internal/agent/discover/screen.go:162](internal/agent/discover/screen.go) (`NoteScreen`), with [internal/agent/report/codex.go:184](internal/agent/report/codex.go)
- **Problem:** a report in between is noticed by comparing times and status, but Codex reports do not set the time that is compared, and leave the change time alone when the status stays the same.
- **Scenario:** a permission question is answered, and a second one arrives before the screen note is written. The row shows `~working` while a question is open, until the next refresh.

### B28. Antigravity's "question" may stay after it is answered

- **Where:** [internal/agent/report/hooks.go:105](internal/agent/report/hooks.go)
- **Problem:** only `PreInvocation` or `Stop` clears it, and there is no screen rule for it.
- **Depends on:** when Antigravity sends `PreInvocation`. SPEC.md says this agent was not run signed in.

### B29. A Codex `SessionEnd` from a subagent removes the session's record

- **Where:** [internal/agent/report/codex.go:164](internal/agent/report/codex.go)
- **Problem:** the record is deleted without looking at who sent the event, unlike the other agents' hooks.
- **Depends on:** Codex sending `SessionEnd` with a subagent's ID, which was not verified.

### B30. A session you are looking at can show as ready for a moment

- **Where:** [internal/agent/discover/collect.go:74](internal/agent/discover/collect.go), [internal/agent/discover/seen.go:110](internal/agent/discover/seen.go)
- **Problem:** the quick refresh of reports uses the times of your last key presses from the last full refresh.
- **Scenario:** you type in the agent's pane and it finishes. The row is in READY until the next full refresh.

### B31. A reused process number can point to the wrong pane

- **Where:** [internal/platform/proc_windows.go:48](internal/platform/proc_windows.go), [internal/agent/discover/collect.go:231](internal/agent/discover/collect.go), [internal/agent/report/hooks.go:164](internal/agent/report/hooks.go)
- **Problem:** the parent of a process is followed by number, without checking that the parent started first.
- **Scenario:** an agent's parent has ended and its number now belongs to a shell in another pane. The agent is shown in that pane, or a hook's report is given to the wrong process or dropped.

### B32. The folder of a 32-bit program is probably its start folder

- **Where:** [internal/platform/proc_windows.go:197](internal/platform/proc_windows.go) (`ProcessFolder`)
- **Problem:** it reads the 64-bit process data. A 32-bit program keeps its current folder in the 32-bit copy.

### B33. Two reports can use the same file name

- **Where:** [internal/agent/report/report.go:101](internal/agent/report/report.go) and [internal/agent/report/codex.go:161](internal/agent/report/codex.go)
- **Scenario:** a report from an agent named `codex-12` with process 34 writes `codex-12-34.json`, which is also the file of Codex process 12 with session `34`. Its "ended" deletes that file. Only programs on this machine can do this.

### B34. A server command after an option's value is taken for a session

- **Where:** [internal/agent/names/process.go:41](internal/agent/names/process.go)
- **Problem:** only the first argument that is not an option is looked at.
- **Scenario:** `codex -m gpt-5 mcp` is listed as an agent, because `gpt-5` ends the search. A session started as `codex "serve"` is hidden.

### B35. Temporary files of reports are never removed

- **Where:** [internal/platform/files.go:29](internal/platform/files.go) (`WriteFile`)
- **Scenario:** a hook is ended between making the temporary file and renaming it. `.taskmux-*.tmp` stays in `~/.taskmux/sessions`.

## Setup, settings and plugins

### B39. Saving a file that is a link replaces the link

- **Where:** [internal/platform/files.go:28](internal/platform/files.go) (`WriteFile`), used for every config edit
- **Scenario:** `~/.psmux.conf`, `~/.gemini/settings.json`, `~/.codex/hooks.json` or `~/.taskmux.json` is a symlink into a dotfiles repo. After setup, remove or a settings save, it is a plain file and the repo's copy no longer changes. Special permissions and the hidden attribute are lost too.

### B40. `/reload` in pi keeps the old place of `taskmux.exe`

- **Where:** [internal/agent/connect/plugins/pi.js:31](internal/agent/connect/plugins/pi.js)
- **Problem:** the reporter is made once and kept for as long as pi runs, with the old path in it.
- **Scenario:** move `taskmux.exe`, run `taskmux setup pi`, and type `/reload` as setup says. Nothing is reported until pi is restarted.

### B41. Remove leaves traces when the file changed after setup

- **Where:** [internal/agent/connect/setup.go:337](internal/agent/connect/setup.go), [internal/agent/connect/hookfile.go:226](internal/agent/connect/hookfile.go), [internal/agent/connect/setup_psmux.go:76](internal/agent/connect/setup_psmux.go)
- **Problem:** when the file is not as setup left it, only our entries are taken out. The file and the keys that setup made stay.
- **Scenario:** setup makes `~/.cursor/hooks.json` and the agent writes it again in its own layout. Remove leaves `{"version":1,"hooks":{}}`. Antigravity is left with `{}` and psmux with an empty `.psmux.conf`.
- **Also:** `~/.taskmux/setup/<agent>.json`, a full copy of your config, stays for good when there was nothing left to undo (`setup.go:349`). The record is saved before the file is written (`setup.go:306`), so a failed write loses the note that setup made the file.

### B42. OpenCode shows as connected when its entry is missing

- **Where:** [internal/agent/connect/setup.go:202](internal/agent/connect/setup.go) (`opencodeStatus`)
- **Problem:** only `tui.js` is checked, not the entry in `tui.json` that OpenCode 1 needs.
- **Scenario:** the entry was removed by hand. `taskmux setup` and `doctor` say "connected", and doctor's advice is to restart OpenCode, not to run setup.
- **Also:** after an upgrade from OpenCode 1 to 2, the old entry stays in `tui.json` (`setup.go:384`). Whether the plugin is then loaded twice was not verified.

### B43. A file that starts with a byte order mark is refused

- **Where:** [internal/config/config.go:161](internal/config/config.go); also `setup.go:471`, `hookfile.go:70` and `setup_antigravity.go:38`
- **Scenario:** `~/.taskmux.json` was saved by Windows PowerShell 5 with `Out-File -Encoding utf8`, or by an old Notepad. Loading fails with "invalid character 'ï'", and every setting is refused. The same goes for an agent's config during setup. Nothing is overwritten.

### B44. Two saves of the settings at once lose one

- **Where:** [internal/config/config.go:188](internal/config/config.go) (`UpdateConfig`)
- **Problem:** the file is read, changed and written with no lock.
- **Scenario:** the dock is resized in one window while a hide command runs in another. The second write wins.

### B45. A plugin stops reporting when one report hangs

- **Where:** [internal/agent/connect/plugins/reporter.js:26](internal/agent/connect/plugins/reporter.js)
- **Problem:** the `taskmux report` it starts has no time limit, and nothing more is sent while one is running.
- **Scenario:** the child hangs, for example held by antivirus. The plugin sends nothing more for as long as the agent runs.

### B46. Two questions at once in pi are counted as one

- **Where:** [internal/agent/connect/plugins/pi.js:38](internal/agent/connect/plugins/pi.js)
- **Scenario:** two dialogs are open. When the first closes, pi is reported as idle or working while the other is still open.
- **Depends on:** pi allowing two dialogs at once.

### B47. Setup fails when `--version` prints no version number

- **Where:** [internal/agent/connect/setup.go:186](internal/agent/connect/setup.go) (`programVersion`)
- **Scenario:** for pi, Gemini, Copilot, Cursor and Antigravity the version is not used. Still, a version that is printed to the error output, or in another form, makes setup fail with `--version printed ""`.

## Interface

### B52. The footer says "(chosen)" for a window that Enter will not switch

- **Where:** [internal/ui/ui.go:976](internal/ui/ui.go), with `ChooseClient` in [internal/psmux/psmux.go:245](internal/psmux/psmux.go)
- **Scenario:** with two psmux servers, press `t` to choose a window on one, then select an agent on the other. The footer names the chosen window, but Enter switches the window last used on the agent's server.

### B53. Sessions are changed while background work reads them

- **Where:** [internal/ui/ui.go:172](internal/ui/ui.go), with `MarkReady`, `AddCheckouts`, `BuildListing` and `Counts.Fill` writing, and the commands at `ui.go:580`, `ui.go:615`, `dock.go:500` and `goto.go:68` reading
- **Problem:** this is a data race. It has no visible effect today, because what is read is only compared with one value. The race detector would report it.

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
