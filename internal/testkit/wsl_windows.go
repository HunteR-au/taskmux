package testkit

import (
	"cmp"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"taskmux/internal/wsl"
)

// Distro gives a test an empty folder in a distro of WSL: its name there and
// on Windows. Tests that need one are skipped when the distro does not run,
// and never start it. It is Ubuntu unless TASKMUX_TEST_DISTRO names another.
func Distro(t *testing.T) (distro, linux, windows string) {
	t.Helper()
	distro = cmp.Or(os.Getenv("TASKMUX_TEST_DISTRO"), "Ubuntu")
	if !wsl.IsRunning(distro) {
		t.Skipf("%s of WSL is not running", distro)
	}
	linux = InDistro(t, distro, "/", `mkdir -p "$HOME/tmx-git" && mktemp -d "$HOME/tmx-git/XXXXXX"`)
	if !strings.HasPrefix(linux, "/") {
		t.Fatalf("no folder in %s: %q", distro, linux)
	}
	t.Cleanup(func() {
		InDistro(t, distro, "/", `rm -rf "$1"; rmdir "$HOME/tmx-git" 2>/dev/null; true`, linux)
	})
	return distro, linux, wsl.ToWindows(distro, "", linux)
}

// InDistro runs a shell script in a folder of a distro. args are its $1 and
// so on.
func InDistro(t *testing.T, distro, dir, script string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	argv := append([]string{"sh", "-c", `cd "$0" && ` + script, dir}, args...)
	out, err := wsl.Command(ctx, distro, argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("in %s: %s: %v\n%s", distro, script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// DistroRepo is TestRepo in a distro: a main checkout and a worktree on the
// branch feat/login, both made by the distro's git and named as Windows does.
// One file there can be run.
func DistroRepo(t *testing.T) (distro, main, tree string) {
	t.Helper()
	distro, linux, windows := Distro(t)
	InDistro(t, distro, linux, `mkdir -p api/web && cd api && git init -q -b main && git config user.name t && git config user.email t@example.invalid &&
		printf '1\n2\n3\n' > a.txt && echo b > web/b.txt && echo '*.log' > .gitignore && printf '#!/bin/sh\n' > run.sh && chmod 755 run.sh &&
		git add . && git commit -qm first && git worktree add -q -b feat/login ../api.worktrees/feat-login`)
	return distro, windows + `\api`, windows + `\api.worktrees\feat-login`
}
