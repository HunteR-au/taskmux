package platform_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"taskmux/internal/platform"
)

func TestWriteFileKeepsALink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles", "real.json"), filepath.Join(dir, "link.json")
	os.MkdirAll(filepath.Dir(target), 0o755)
	os.WriteFile(target, []byte("old"), 0o600)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("cannot make a symlink here: ", err)
	}
	if err := platform.WriteFile(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", fi, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Errorf("what it points to holds %q", b)
	}
	// A file that is not there yet is made as before.
	fresh := filepath.Join(dir, "fresh.json")
	if err := platform.WriteFile(fresh, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(fresh); string(b) != "x" {
		t.Errorf("a new file holds %q", b)
	}
}

func TestParentThatStartedLaterIsNotTheParent(t *testing.T) {
	child := exec.Command("ping", "-n", "3", "127.0.0.1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer child.Process.Kill()
	us, it := uint32(os.Getpid()), uint32(child.Process.Pid)
	if got := platform.ParentOf(map[uint32]platform.Process{it: {Parent: us}}, it); got != us {
		t.Errorf("our child: parent %d, want %d", got, us)
	}
	// As if our parent had ended and its number went to a newer process.
	table := map[uint32]platform.Process{us: {Parent: it}}
	if got := platform.ParentOf(table, us); got != 0 {
		t.Errorf("a process that started after us: %d", got)
	}
	if platform.IsUnder(table, us, it) {
		t.Error("we are not under it")
	}
}
