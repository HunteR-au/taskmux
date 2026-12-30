package config

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ProgramRule tells how to start a program again in another worktree.
type ProgramRule struct {
	Program    string            `json:"program"`
	Args       string            `json:"args,omitempty"` // what its arguments look like, with * and ?
	Venv       string            `json:"venv,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	SetArgs    map[string]string `json:"set_args,omitempty"`
	RemoveArgs []string          `json:"remove_args,omitempty"`
	Before     []string          `json:"before,omitempty"` // commands
	Run        string            `json:"run,omitempty"`    // a command in place of the program's own
}

var AnyPlaceholder = regexp.MustCompile(`\{port\+(\d+)\}`)

func (r ProgramRule) check() error {
	if r.Program == "" {
		return errors.New("needs a program")
	}
	if r.Run != "" && len(r.SetArgs)+len(r.RemoveArgs) > 0 {
		return errors.New("run replaces the whole command, so set_args and remove_args do nothing")
	}
	texts := append([]string{r.Venv, r.Run}, r.Before...)
	for _, m := range []map[string]string{r.Env, r.SetArgs} {
		for k, v := range m {
			if k == "" || strings.Contains(k, "=") {
				return fmt.Errorf("%q cannot be a name", k)
			}
			texts = append(texts, v)
		}
	}
	for _, t := range texts {
		for _, m := range AnyPlaceholder.FindAllStringSubmatch(t, -1) {
			if n, err := strconv.Atoi(m[1]); err != nil || n >= PortsEach {
				return fmt.Errorf("%s: a worktree has %d ports, so the last one is {port+%d}", m[0], PortsEach, PortsEach-1)
			}
		}
	}
	return nil
}

// PortsEach is how many ports of its own a worktree gets.
const PortsEach = 10
