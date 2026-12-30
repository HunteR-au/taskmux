package connect

import (
	"reflect"
	"strings"
	"testing"

	"taskmux/internal/agent/names"
)

func TestConnectionsOfEachSystem(t *testing.T) {
	has := func(list []Connection, name string) bool {
		for _, c := range list {
			if c.Name == name {
				return true
			}
		}
		return false
	}
	if !has(connectionsOn("windows"), "psmux") || has(connectionsOn("linux"), "psmux") {
		t.Error("psmux is a program of Windows only")
	}
	if !has(connectionsOn("linux"), "gemini") || len(connectionsOn("linux")) != len(connectionsOn("windows"))-1 {
		t.Error("the agents are the same on both")
	}
	if got := elsewhereOn("linux"); strings.Contains(got, ".exe") || !Connected(got) || Current(got) {
		t.Errorf("in a distro: %q", got)
	}
	if got := elsewhereOn("windows"); got != names.ConnectedElsewhere || !Connected(got) || Current(got) {
		t.Errorf("on Windows: %q", got)
	}
	if !Current("connected, once you have trusted the hooks in Codex") || Connected(names.NotConnected) {
		t.Error("connected and current")
	}
}

func TestSetupForADistro(t *testing.T) {
	var distro string
	var passed []string
	old := setupInDistro
	defer func() { setupInDistro = old }()
	run := func(args ...string) error {
		distro, passed = "", nil
		return RunSetup(args)
	}
	setupInDistro = func(d string, args []string) error { distro, passed = d, args; return nil }
	for line, want := range map[string]string{
		"--wsl Ubuntu gemini":                "Ubuntu: setup gemini",
		"--wsl Ubuntu --remove --yes gemini": "Ubuntu: setup --remove --yes gemini",
		"--wsl=Ubuntu gemini --yes":          "Ubuntu: setup --yes gemini",
		"gemini --wsl kali-linux --remove":   "kali-linux: setup --remove gemini",
		"--wsl Ubuntu":                       "Ubuntu: setup",
		// Nothing that a shell in the distro would read as more than a name.
		"--wsl Ubuntu gemini;id": "", "--wsl Ubuntu $(id)": "", "--wsl Ubuntu Gemini": "",
	} {
		err := run(strings.Fields(line)...)
		got := ""
		if distro != "" {
			got = strings.Join(append([]string{distro + ": setup"}, passed...), " ")
		}
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q (%v), want %q", line, got, err, want)
		}
	}
	// The helper in a distro has no distros of its own.
	setupInDistro = nil
	if err := run("--wsl", "Ubuntu", "gemini"); err == nil || !strings.Contains(err.Error(), "--wsl is for taskmux on Windows") {
		t.Errorf("without WSL: %v", err)
	}
}

func TestParseHostStatus(t *testing.T) {
	answer := `{"helper":"abc","agents":[{"agent":"gemini","program":"gemini","installed":true,"status":"connected"}]}`
	want := HostStatus{Helper: "abc", Agents: []AgentStatus{{"gemini", "gemini", true, "connected"}}}
	for _, out := range []string{answer, answer + "\n", "Welcome to Ubuntu\r\n\r\n" + answer + "\r\n"} {
		if got, err := ParseHostStatus([]byte(out)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v (%v)", out, got, err)
		}
	}
	for _, bad := range []string{"", "\n", "taskmux: flag provided but not defined: -json", "{}", `{"agents":`, answer + "\nbye"} {
		if _, err := ParseHostStatus([]byte(bad)); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestProgramsOfADistro(t *testing.T) {
	for dir, want := range map[string]bool{
		"/mnt/c/Users/me/AppData/Roaming/npm": true, "/mnt/c": true, "/mnt/g/x": true,
		"/usr/local/bin": false, "/mnt/wsl/x": false, "/mnt/data/bin": false, "/mnt/": false, "/mnt/C/x": false, "": false,
	} {
		if got := onWindowsDrive(dir, "/mnt/"); got != want {
			t.Errorf("%q on a drive of Windows = %v", dir, got)
		}
	}
	if onWindowsDrive("/mnt/c/x", "") || !onWindowsDrive("/c/x", "/") {
		t.Error("the drives are where the distro's settings put them")
	}
	path := "/home/me/.local/bin:/usr/bin::/mnt/c/Program Files/nodejs/:/mnt/c/Users/me/AppData/Roaming/npm:/snap/bin"
	if got := strings.Join(ownFolders(path, "/mnt/"), ":"); got != "/home/me/.local/bin:/usr/bin:/snap/bin" {
		t.Errorf("folders = %q", got)
	}
	if got := strings.Join(ownFolders(path, ""), ":"); strings.Count(got, ":") != 4 {
		t.Errorf("not WSL: folders = %q", got)
	}
	// What an interactive shell printed: its own greeting, an alias, and the
	// programs that were found.
	out := "Welcome back\r\n/home/me/.nvm/versions/node/v22.1.0/bin/gemini\nalias pi='pi --x'\n/usr/bin/gemini\n/mnt/c/Users/me/AppData/Roaming/npm/copilot\n/usr/bin/vim\n /usr/local/bin/codex \n"
	want := map[string]string{"gemini": "/home/me/.nvm/versions/node/v22.1.0/bin/gemini", "codex": "/usr/local/bin/codex"}
	if got := shellAnswer(out, "/mnt/", knownPrograms()); !reflect.DeepEqual(got, want) {
		t.Errorf("shell answer = %v", got)
	}
	known := strings.Join(knownPrograms(), " ")
	if known != "agy claude codex copilot cursor-agent gemini opencode pi" {
		t.Errorf("known programs = %q", known)
	}
}

func TestHooksOfADistro(t *testing.T) {
	const helper = "/root/.local/share/taskmux/taskmux"
	for _, describe := range []func(string) (HookFile, error){GeminiFile, CursorFile, CodexFile} {
		f, err := describe(helper)
		if err != nil {
			t.Fatal(err)
		}
		b, _, err := f.Add(nil)
		if err != nil || strings.Count(string(b), helper+" report "+f.agent) != len(f.entries) || strings.Contains(string(b), ".exe") {
			t.Errorf("%s: %s (%v)", f.agent, b, err)
		}
		if _, events, _, _ := f.Parse(b); !f.UpToDate(events) {
			t.Errorf("%s: its own hooks are not seen as its own", f.agent)
		}
		if left, changed, err := f.Remove(b); err != nil || !changed || strings.Contains(string(left), "taskmux") {
			t.Errorf("%s: removing left %s (%v)", f.agent, left, err)
		}
	}
	for _, bad := range []string{"/home/a b/.local/share/taskmux/taskmux", "/home/me/$(id)/taskmux", "/home/me/.local/bin/other"} {
		if _, err := PlainExe(bad); err == nil {
			t.Errorf("%s: a hook must not run it", bad)
		}
	}
	if !strings.Contains(PluginFor(PiPlugin, helper), `const TASKMUX = "`+helper+`"`) {
		t.Error("the plugin does not name the helper")
	}
	if b, _, err := AddAntigravity(nil, helper); err != nil || strings.Count(string(b), helper+" report antigravity") != 4 {
		t.Errorf("antigravity: %s (%v)", b, err)
	}
	if !strings.Contains(CopilotFile(helper), `"exec": "`+helper+`"`) {
		t.Error("copilot does not run the helper")
	}
}
