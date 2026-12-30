package connect

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The keys go into your psmux config between two marks, so that they can be
// taken out again.
const (
	keysBegin = "# taskmux keys: begin"
	keysEnd   = "# taskmux keys: end"
)

var (
	keysBlock = regexp.MustCompile(`(?s)(\r?\n)?` + keysBegin + `.*?` + keysEnd + `(\r?\n)?`)
	keysTaken = regexp.MustCompile(`(?m)^[ \t]*bind(?:-key)?[ \t]+(?:-(?:T[ \t]+prefix|r)[ \t]+)*["']?([gG])["']?[ \t]`)
)

func psmuxConfigPath() (string, error) {
	if p := os.Getenv("PSMUX_CONFIG_FILE"); filepath.IsAbs(p) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	// psmux reads only the first of these that exists.
	for _, name := range []string{".psmux.conf", ".psmuxrc", ".tmux.conf", `.config\psmux\psmux.conf`} {
		if p := filepath.Join(home, name); fileExists(p) {
			return p, nil
		}
	}
	return filepath.Join(home, ".psmux.conf"), nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func PsmuxKeys(exe string) (string, error) {
	if strings.ContainsAny(exe, `'"$#%;`+"`") {
		return "", fmt.Errorf("psmux cannot run %s from a key; move taskmux.exe to a folder without special characters", exe)
	}
	exe = filepath.ToSlash(exe) // psmux may read a backslash as an escape
	return keysBegin + "\n" +
		fmt.Sprintf("bind-key g display-popup -E -w 80%% -h 60%% \"& '%s' pick\"\n", exe) +
		fmt.Sprintf("bind-key G run-shell \"& '%s' go --next\"\n", exe) +
		keysEnd + "\n", nil
}

func AddPsmuxKeys(src []byte, keys string) ([]byte, bool, error) {
	if bytes.Contains(src, []byte("\r\n")) {
		keys = strings.ReplaceAll(keys, "\n", "\r\n")
	}
	rest, _, _ := RemovePsmuxKeys(src)
	if m := keysTaken.FindSubmatch(rest); m != nil {
		return nil, false, fmt.Errorf("the key %s is already used there; add these with other keys:\n%s", m[1], keys)
	}
	if bytes.Contains(src, []byte(keys)) {
		return src, false, nil
	}
	out := bytes.Clone(rest)
	if len(out) > 0 && !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, '\n')
	}
	return append(out, keys...), true, nil
}

func RemovePsmuxKeys(src []byte) ([]byte, bool, error) {
	at := keysBlock.FindSubmatchIndex(src)
	if at == nil {
		return src, false, nil
	}
	keep := 0
	if at[2] >= 0 {
		keep = at[3] - at[2] // the line break before the block belongs to your last line
	}
	return append(bytes.Clone(src[:at[0]+keep]), src[at[1]:]...), true, nil
}

func psmuxEdit(path, keys string) configEdit {
	return configEdit{
		agent: "psmux", path: path,
		what:   "prefix g opens taskmux pick in a popup, prefix G goes to the agent that has waited longest",
		add:    func(b []byte) ([]byte, bool, error) { return AddPsmuxKeys(b, keys) },
		remove: RemovePsmuxKeys,
	}
}

func PsmuxSetup(remove bool) (Plan, error) {
	path, err := psmuxConfigPath()
	if err != nil {
		return Plan{}, err
	}
	if remove {
		p := Plan{after: "Open psmux sessions keep the keys until psmux restarts."}
		if err := p.undo(psmuxEdit(path, "")); err != nil {
			return p, err
		}
		return p, p.forget("psmux")
	}
	exe, err := os.Executable()
	if err != nil {
		return Plan{}, err
	}
	keys, err := PsmuxKeys(exe)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{after: "For sessions that are already open, run in each: psmux source-file " + filepath.ToSlash(path)}
	return p, p.edit(psmuxEdit(path, keys))
}

func PsmuxStatus() string {
	path, err := psmuxConfigPath()
	if err != nil {
		return err.Error()
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err.Error()
	}
	if _, ours, _ := RemovePsmuxKeys(b); !ours {
		return "keys not added"
	}
	if exe, err := os.Executable(); err == nil {
		if keys, err := PsmuxKeys(exe); err == nil {
			if _, changed, _ := AddPsmuxKeys(b, keys); changed {
				return "keys are for another taskmux.exe; run: taskmux setup psmux"
			}
		}
	}
	return "keys added"
}
