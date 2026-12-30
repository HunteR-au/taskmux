# taskmux

`taskmux` shows which coding agents need you and where they are in psmux. It runs on Windows, and also sees the agents in [WSL](#wsl).

It can tell what these are doing: Claude Code, OpenCode, Codex, Copilot CLI, Gemini CLI, pi, Cursor CLI and Antigravity CLI. Other agents in psmux are listed too, but only as "status unknown". The design is in [SPEC.md](SPEC.md).

**Tested with:** psmux 3.4.0, OpenCode 1.19.2 and 2.6.7, Codex 0.180.0, Copilot CLI 1.0.129, Gemini CLI 0.74.1 and pi 0.80.3.

**Not tested with a real session:** Cursor CLI (2026.12.23) and Antigravity CLI (1.6.4), because that needs a sign-in. The programs were started up to their sign-in screens, and their hooks were run by a stand-in.

## Build

```powershell
.\build.ps1
```

That makes one file, `taskmux.exe`, which is all there is to copy. It carries a Linux build of itself for [WSL](#wsl). `go build -o taskmux.exe .` works too, without that part: it then looks for `taskmux-linux-amd64` beside the .exe.

`taskmux --version` says which build it is: the tag of a release, what `git describe` says for `build.ps1`, and `dev` with the commit for a plain `go build`.

### Release

A tag that starts with `v` makes a release on GitHub, with `taskmux.exe` and its SHA-256:

```powershell
git tag v0.1.0
git push origin v0.1.0
```

[The workflow](.github/workflows/release.yml) runs the tests and `build.ps1` on Windows first. A tag with a `-` in it, such as `v0.2.0-rc.1`, becomes a pre-release. Started by hand under Actions, it only builds, and keeps `taskmux.exe` with the run.

## Use

```powershell
taskmux                      # print the list once
taskmux ui                   # watch window; press ? for keys
taskmux go <name|id>         # switch psmux to a session
taskmux go --next            # switch to the session that has waited longest
taskmux new <branch>         # start work in a new worktree, with an agent and a shell
taskmux finish [branch]      # merge it and clean up; --pr for a pull request instead
taskmux drop [branch]        # clean up without merging
taskmux clean                # offer to remove what is already merged
taskmux diff [branch|name]   # show what changed; without a name, in this folder
taskmux hide <name|id>       # also: --name <glob>, --cwd <folder>, --agent <name>
taskmux rules                # list hide rules; remove one with: taskmux unhide <number>
```

Options: `--all`, `--psmux` (only sessions in psmux), `--agent a,b`, `--older-than 2h`, `--json`.

In the watch window, `Enter` or a row number switches your last used psmux window to that agent. `o` opens it in the watch window instead; detach to return.

## Branches and changes

Rows of agents that work in a git repo show the branch and how many lines it added and deleted.

- The count starts where the branch left the repo's main branch. It includes uncommitted work and new files that git does not ignore. On the main branch itself, only uncommitted work counts.
- Counts are updated about every 10 seconds, and less often in large repos.
- `d`, or `taskmux diff`, shows the changes with git's own diff and pager, so your git settings apply. `q` goes back to the list.
- `v` opens the worktree in your editor. Choose one under [Settings](#settings).
- In a worktree, the folder column shows the name of the repo.

Two groups come from this:

| Group | Means |
|---|---|
| READY | The agent finished something since you last looked. It moves to IDLE when you go to it, or press a key in a psmux window that shows it. `go --next` and `n` go to these after the ones that need you |
| NO AGENT | A git worktree that no agent works in. `Enter` goes to a psmux pane in that folder, if there is one. Only repos where a session or psmux pane is open, or that are in your settings, are searched |

Only agents in a psmux pane can be READY, because `taskmux` cannot see when you look at the others.

## Start work

```powershell
taskmux new fix/login --task "The login page shows an error after 30 minutes. Find out why."
```

Run it anywhere in the repo. It makes the branch and a worktree in `<repo>.worktrees` beside the repo, opens a psmux session for it, and switches to that. The session has the agent in one window and a shell in a second, or a [copy of your window](#copy-your-window). If a step fails, everything it made is removed again.

| Option | Does |
|---|---|
| `--task "<text>"` | What the agent should do. Without it, the agent just opens |
| `--fork` | Go on with a [copy of the conversation](#fork-a-conversation) of the agent that is open in the main checkout |
| `--agent <name>` | Which agent; `none` for only a shell. Otherwise the one in the copied window, or the one in your settings |
| `--from <branch or commit>` | Where to start. Otherwise the commit that is open in the main checkout |
| `--with-changes` | Move the uncommitted changes there, new files included. Otherwise they stay, and `new` says so |
| `--dry-run` | Only show what would happen |

- A branch that exists is opened as it is. One that is only on `origin` is continued from there; `new` does not fetch first.
- The session is not part of the terminal you ran this in. A window stays open as a shell when its agent ends.
- While such a session is open it uses `taskmux.exe`, so building over that file can fail. End the session, or rename the file first.

What a repo needs goes in `~/.taskmux.json`, by the folder of its main checkout:

```json
{
  "agent": "claude",
  "projects": {
    "G:/work/api": {
      "copy": [".env", "certs/"],
      "setup": ["py -m venv .venv", ".venv/Scripts/pip install -r requirements.txt"]
    }
  }
}
```

- **`copy`**: files that git does not track, written as in `.gitignore`. Files named by a `.worktreeinclude` in the repo are copied too, if git ignores them; Claude Code uses the same file.
- **`setup`**: commands that run one after another in a shell of the new session, in the worktree's folder. They are written for your default psmux shell. The agent does not wait for them. If one fails, the rest are skipped. They can use `TASKMUX_MAIN`, `TASKMUX_ROOT`, `TASKMUX_BRANCH` and `TASKMUX_PORT`, and the placeholders below.
- **`agent`**: for all repos, or inside a project for one. Without it, the first installed one is used, Claude Code before others.
- **`worktrees`** (beside `projects`): another folder for worktrees, such as `"D:/trees/{repo}"`. `{main}` is the main checkout.

### Copy your window

When an agent is open in the main checkout, in psmux, `new` copies the window it is in: the same panes in the same places, each in the matching folder. With several, it takes the window you run it in, or else the one you used last. Your own window is not changed.

The agent starts a new conversation in its pane, or with `--fork` a copy of the old one. The other panes are plain shells, unless a rule in `~/.taskmux.json` says how to start the program that runs there:

```json
{
  "projects": {
    "G:/work/api": {
      "setup": ["py -m venv .venv", ".venv/Scripts/pip install -r requirements.txt"],
      "programs": [
        {
          "program": "uvicorn", "args": "* --reload*",
          "venv": ".venv",
          "set_args": { "--port": "{port}" },
          "env": { "DATABASE_URL": "sqlite:///{root}/dev.db" }
        },
        { "program": "npm", "args": "run dev*", "before": ["npm ci"], "set_args": { "--port": "{port+1}" } }
      ]
    }
  },
  "programs": [{ "program": "nvim" }]
}
```

| Part | Means |
|---|---|
| `program` | What you typed, such as `npm`, `uvicorn` or `python`. `py` and `python` are the same here. `python -m uvicorn` and `python manage.py` match as `uvicorn` and `manage` too |
| `args` | Which arguments it must have; `*` is anything. Without it, any |
| `venv` | A Python environment in the worktree to use. `setup` has to make it, because one cannot be copied |
| `env` | Variables to set. Those of the running program are not copied |
| `set_args` | Options to change or add. `""` is for one without a value |
| `remove_args` | Options to leave out. `"--x *"` also leaves out the value after it |
| `before` | Commands to run first |
| `run` | A command to use in place of the program's own |

- The program keeps its own arguments, with paths in the main checkout changed to the worktree. The first rule that fits is used; the ones of the project come first.
- Programs wait until `setup` is done. If it fails, they are not started, and the pane says which command that would have been. `Ctrl+C` stops the waiting. When a program ends, its pane stays open as a shell.
- **Placeholders:** `{root}` and `{main}` (the folders, with `/`), `{branch}`, and `{port}` to `{port+9}`: ten ports that belong to this worktree.
- **Branch names:** `{branch}` and `{root}` go into a command as they are. A branch whose name has a character that a shell acts on, such as `;`, `&` or `$`, is refused when one of your commands uses them.
- `taskmux new <branch> --dry-run` shows every pane, the rule it matched and the exact command. For a program without a rule, it shows what to write one for.
- These rules are only read from your own settings, never from a repo.

### Fork a conversation

```powershell
taskmux new fix/login --fork --task "Build the second option"
```

With `--fork`, the new agent knows everything the agent in the copied window was told. That one keeps its own conversation. It works for Claude Code, Codex and pi; for Codex and pi, `taskmux setup` has to be done.

- The old conversation is about files in the main checkout. With `--task`, the copy is told to use the worktree instead. Without it, `new` reminds you to say so.
- Uncommitted changes the agent made stay in the main checkout, so the copy cannot see them. `--with-changes` moves them.
- If the agent is still working, its last step can be missing in the copy.

## Finish work

Without a branch, these mean the worktree of the current folder. They work on any worktree of the repo, also ones that `taskmux` did not make.

| Command | Does |
|---|---|
| `taskmux finish [branch]` | Merges the branch into the one it came from, always with a merge commit. Then removes the worktree, its psmux session and the branch |
| `taskmux finish [branch] --pr` | Pushes the branch and opens the page for a new pull request on GitHub, or for a new merge request on [GitLab](#gitlab). The worktree stays |
| `taskmux drop [branch]` | Removes all of it without merging. First lists the files and commits that would be lost, and asks |
| `taskmux clean` | Fetches from `origin`, then offers every worktree whose work is already merged, one by one. It also finds squashed and rebased pull requests |

`--yes` skips the question for `drop` and `clean`. `clean --yes` still keeps every worktree with commits that exist nowhere else.

- **Nothing changes** when there are uncommitted changes in the worktree or in the checkout it is merged into, when an agent there is busy or its status is unknown, or when the merge has conflicts. The message says what to do. New files in the main checkout do not matter.
- **Files that git ignores are deleted too,** such as `.env` or build output.
- Run from inside the worktree's own session, the window goes to the main checkout's session if that is open in the same psmux, or else to another session. The session then ends.
- An agent that is open there outside that session, for example in the desktop app, has to be closed first. So does a pane of another session.
- `finish` and `clean` also wait for helix or vim to be closed in that session, because text that is not saved would be lost. `drop` names them and asks.
- When a program still uses the folder, the folder and the branch stay. `taskmux` and `taskmux doctor` show that for a day. Close the program and run the command again.
- The last commit of everything removed is in `~/.taskmux/removed.txt`. `git branch <name> <commit>` brings it back; git keeps such commits for some weeks.

## Keys for all this

These work in `ui`, `dock` and `pick`:

| Key | Does |
|---|---|
| `w` | New work, in the repo of the selected row. A form asks for the branch, the task, whether to fork, and whether to move uncommitted changes. `Tab` goes to the next line, `Space` ticks a box, `Enter` starts |
| `d` | Show the changes |
| `v` | Open the worktree in your [editor](#editor). In the main checkout, that opens |
| `f` | Finish the selected worktree: then `m` merges it, `p` opens a pull request |
| `D` | Drop the selected worktree. Shows what would be lost, and asks |

If the selected agent is open in the main checkout, `w` copies its window. The form names the window it will copy. For another agent or another starting point, use `taskmux new`.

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

This adds two keys after your psmux prefix: `g` opens the picker in a popup, and `G` goes straight to the agent that has waited longest, or else the one that has been ready longest. If you already use `g` or `G` there, it changes nothing and prints the lines to add yourself.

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

## WSL

Agents that run in a psmux pane with `wsl.exe` are listed like the others, with their pane, folder and branch. Only WSL 2.

- **Nothing to install.** The first time a pane shows a distro, `taskmux.exe` puts a helper into it, at `~/.local/share/taskmux/taskmux`, and replaces it when `taskmux.exe` is newer. Nothing else in the distro is changed. Other agents than Claude Code still need `setup`, see below.
- **Several distros** work at the same time. A distro that is stopped is never started, and the ones of Docker Desktop are left alone.
- **Folders** are shown under the name that Windows has for them: `G:\work\api` for `/mnt/g/work/api`, and `\\wsl.localhost\Ubuntu\home\you\api` for `/home/you/api`.
- **`finish`, `drop` and `clean`** keep a worktree while a program in a distro is in its folder, also one outside psmux. Windows itself would remove the folder under it.
- **A repo inside a distro** is handled by that distro's git: counts, `diff`, `new`, `finish`, `drop` and `clean`, also the push and fetch, with the keys you have there. Its worktrees have to be in the same distro. In the settings, name it as `//wsl.localhost/Ubuntu/home/you/api`.
- **`taskmux new` for an agent in a distro** starts the agent there: when the repo is in the distro, or when the window that is copied has its agent there. For a repo on a Windows drive the worktree is then made by the distro's git, because a worktree of one git is broken for the other. Windows git calls such a worktree "prunable"; do not run `git worktree prune` there.
- **Ports** of a new worktree are also checked in the distro when its agent runs there.
- **`taskmux` typed in a distro** runs `taskmux.exe`, when `~/.local/share/taskmux` is on your PATH there.

```powershell
taskmux setup --wsl Ubuntu gemini            # connect Gemini CLI in that distro
taskmux setup --wsl Ubuntu --remove gemini
taskmux setup                                # also lists every running distro
```

`setup --wsl` starts the distro if it is stopped, because you named it.

To keep the helper out, in `~/.taskmux.json`:

```json
{ "wsl": { "install": false } }
```

or `{ "wsl": { "distros": ["Ubuntu"] } }` for only some. Without the helper, panes of that distro are not looked into, and `finish`, `drop` and `clean` refuse while one is open.

**Tested with:** WSL 3.0.5 and Ubuntu, with stand-ins for the agents. No real agent was run in a distro yet.

**Good to know:**

- With WSL's default networking (NAT), a program in a distro cannot reach a server on Windows through `localhost`. `taskmux doctor` says which mode is on.
- A status that was read from the screen (`~`) can replace a newer report of an agent in a distro for a moment.
- One git command in a distro takes about 0.2 seconds, four times as long as on Windows. Counts of a checkout there are updated about every 30 seconds.
- A repo in one distro cannot have an agent of another distro, or worktrees on a Windows drive.
- Git 2.48 or newer on both sides would make worktrees that work for both. That was not tried: the gits here are older.
- Codex in a distro: the check for a refused subagent command is not done, and sessions of a shared server get no pane.

## If something is missing

```powershell
taskmux doctor
```

It shows for each agent whether it is installed, connected and when it last reported, and says what to do about problems. Every distro of WSL has a block of its own.

## Other agents

An agent that `taskmux` cannot ask is still listed under UNKNOWN when it runs in a psmux pane. You can go to it, show it in the dock and hide it.

| Status | Means |
|---|---|
| `not connected` | `taskmux setup` can connect this agent |
| `no report yet` | It is connected but has sent nothing. Codex reports from its first prompt; otherwise restart the agent |
| `status unknown` | `taskmux` has no way to ask this agent yet |

Recognised: Aider, Amp, Antigravity, Auggie, Cline, CodeBuddy, Continue, Copilot, Crush, Cursor, Droid, Gemini, Goose, Grok, iFlow, Kilo, Kimi, Kiro, Letta, Mastra Code, oh-my-pi, pi, Qoder, Qwen Code and Vibe. Not found: agents on another machine, and agents outside psmux.

## What is stored

Agents send their status, session ID, title, folder and process ID to files in `~/.taskmux`. For Codex, also the path of its own session file. The folder `seen` holds one empty file per session, whose time is when you last looked. Prompts, commands and output are never stored. `removed.txt` lists the worktrees that `taskmux` removed, with their branch, folder and last commit. The last problem with a report is in `~/.taskmux/last-report-error.txt`; `taskmux doctor` shows it.

## Settings

Settings for new worktrees are under [Start work](#start-work). Hide rules, the idle cutoff (12 hours by default) and colours are in `~/.taskmux.json` too. Sessions that are working, ready or need you are never hidden by age.

```json
{
  "idle_cutoff": "12h",
  "colors": { "needs_you": "#ff7b72", "claude": "bright-cyan", "header": "none" }
}
```

- **Parts:** `needs_you`, `ready`, `idle`, `working`, `unknown`, `warning`, `text`, `branch`, `dim`, and the backgrounds `header` and `selected`. Or the name of an agent.
- **Colours:** `#ff7b72`, a terminal colour number (0-255), a name such as `red` or `bright-red`, or `none` for the terminal's own.
- An open window picks up changes by itself. Set `NO_COLOR` to turn all colours off.

### Editor

`v` opens the selected worktree in the editor that you choose here:

```json
{ "editor": { "name": "helix", "open": "inline" } }
```

| `name` | `open` |
|---|---|
| `helix`, `vim` | `inline`, unless you say otherwise: in place of the list, which comes back when you quit. In the dock it gets the whole window. `window`: a new psmux window in the session of that worktree |
| `vscode` | Always a window of its own |

- `hx`, `vim` or `code` has to be on PATH.
- **WSL:** a checkout inside a distro, or one whose agent runs in a distro, opens there: helix and vim are the ones of the distro, and VS Code opens a window that is connected to it, which needs its WSL extension. `"wsl": "never"` beside `name` opens the editor of Windows instead.
- A psmux window cannot be opened for a folder with one of `& % ; $ ( ) | < >` or a backquote in its name; `inline` can.
- With `window`, `v` goes to the editor if it has that worktree open already. The window closes when you quit the editor. A row that is not in psmux has no session for it, so only `inline` works there.

### GitLab

`finish --pr` knows github.com and gitlab.com. Name a GitLab of your own here, and it opens the page for a new merge request there:

```json
{ "gitlab": [ { "host": "git.example.com" } ] }
```

- **`host`** is the name in the address of the remote that the branch is pushed to, without a port: `git.example.com` for `git@git.example.com:group/project.git`.
- **`url`** is the address of its pages. Leave it out when that is `https://` and the host, or when the remote is an http address, which says it already. Set it when the pages are elsewhere than ssh, on another port or below a folder: `{ "host": "ssh.example.com", "url": "https://code.example.com/gitlab" }`.
- The page is in the project that was pushed to. For a fork, GitLab offers the project it came from as the target.
- For any other host, `finish --pr` only pushes.

## Code layout

`main_windows.go` reads the command line, and `main_linux.go` is the helper for WSL. The rest is under `internal/`:

| Folder | What it holds |
|---|---|
| `session` | What an agent session is |
| `config` | `~/.taskmux.json`, and the filtering and hiding of the list |
| `agent/names` | Which agents exist, and how their processes are recognized |
| `agent/discover` | Finds what is running and whether it needs you |
| `agent/report` | What agents tell about themselves through hooks and plugins |
| `agent/connect` | `taskmux setup`: installs those hooks and plugins |
| `agent/doctor` | `taskmux doctor` |
| `agent/inside` | What the helper does in a distro of WSL |
| `wsl` | The distros: which run, what their folders are called on Windows, and putting the helper there |
| `worktree` | Start, review and finish work |
| `ui` | The interactive list and the dock (`ui/style`: colours and table cells) |
| `git`, `psmux` | Running those two programs |
| `platform` | What differs between Windows and Linux, and other small helpers |
| `testkit` | Helpers that the tests of several folders share |

Tests sit beside the code they test.

## Test

```powershell
go test ./...
```
