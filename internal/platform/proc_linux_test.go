package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sleeper is a copy of sleep under another name, which runs until the test
// ends. A name can hold anything but a slash.
func sleeper(t *testing.T, name string, attr *syscall.SysProcAttr) *exec.Cmd {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	program, err := os.ReadFile(sleep)
	if err != nil {
		t.Skip(err)
	}
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, program, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(file, "60")
	cmd.Dir = t.TempDir()
	cmd.SysProcAttr = attr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	// For a moment after its start, the kernel has no command line for it.
	for try := 0; try < 200; try++ {
		if _, err := CommandLine(uint32(cmd.Process.Pid)); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cmd
}

func TestStatReadsAnyName(t *testing.T) {
	self := uint32(os.Getpid())
	for _, name := range []string{"plain", "a (b) c", "a) S 1 (b", "((", "))", ") ", "tab\there", "new\nline", "ünï"} {
		pid := uint32(sleeper(t, name, nil).Process.Pid)
		got, fields, ok := stat(pid)
		if !ok || got != name {
			t.Errorf("%q: name %q, read %v", name, got, ok)
			continue
		}
		if len(fields) < 20 || len(fields[0]) != 1 || fields[1] != itoa(self) {
			t.Errorf("%q: what follows the name is %q", name, fields)
		}
		table, err := Processes()
		if err != nil {
			t.Fatal(err)
		}
		if p := table[pid]; p.Parent != self || p.Name != name {
			t.Errorf("%q: in the table as %+v", name, p)
		}
		if _, alive := ProcessStart(pid); !alive {
			t.Errorf("%q: runs, but has no start", name)
		}
	}
	if _, _, ok := stat(0); ok {
		t.Error("there is no process 0")
	}
}

func itoa(n uint32) string { return strconv.FormatUint(uint64(n), 10) }

func TestProcessesHasThisTestAndItsParent(t *testing.T) {
	table, err := Processes()
	if err != nil {
		t.Fatal(err)
	}
	self, parent := uint32(os.Getpid()), uint32(os.Getppid())
	me, ok := table[self]
	if !ok || me.Parent != parent {
		t.Fatalf("this test is %+v, in the table %v; its parent is %d", me, ok, parent)
	}
	exe, _ := os.Executable()
	if me.Name != filepath.Base(exe) {
		t.Errorf("name %q, and the program is %q", me.Name, exe)
	}
	if _, ok := table[parent]; !ok && parent != 0 {
		t.Errorf("the parent %d is not in the table", parent)
	}
	if _, ok := table[1]; !ok {
		t.Error("the first process is not in the table")
	}
	if _, ok := table[0]; ok {
		t.Error("0 is no process")
	}
	if !IsUnder(table, self, parent) || IsUnder(table, parent, self) {
		t.Error("this test was started by its parent, not the other way round")
	}
	if ParentOf(table, self) != parent {
		t.Errorf("ParentOf = %d", ParentOf(table, self))
	}
}

// The kernel keeps 15 characters of a name. The rest is in the program's path.
func TestProcessesGivesLongNamesWhole(t *testing.T) {
	for _, name := range []string{"exactly15chars-", "cursor-agent-with-a-long-name", "fourteen-chars"} {
		pid := uint32(sleeper(t, name, nil).Process.Pid)
		table, err := Processes()
		if err != nil {
			t.Fatal(err)
		}
		if got := table[pid].Name; got != name {
			t.Errorf("%q is in the table as %q", name, got)
		}
		if short, _, _ := stat(pid); short != name[:min(15, len(name))] {
			t.Errorf("%q: the kernel says %q", name, short)
		}
	}
}

func TestProcessStart(t *testing.T) {
	self := uint32(os.Getpid())
	mine, alive := ProcessStart(self)
	if !alive || mine <= 0 {
		t.Fatalf("this test: %d %v", mine, alive)
	}
	one := sleeper(t, "one", nil)
	time.Sleep(50 * time.Millisecond) // more than one tick of the kernel
	two := sleeper(t, "two", nil)
	a, aliveA := ProcessStart(uint32(one.Process.Pid))
	b, aliveB := ProcessStart(uint32(two.Process.Pid))
	if !aliveA || !aliveB || !(mine < a && a < b) {
		t.Errorf("starts %d %d %d, running %v %v", mine, a, b, aliveA, aliveB)
	}
	time.Sleep(30 * time.Millisecond)
	if again, _ := ProcessStart(uint32(one.Process.Pid)); again != a {
		t.Errorf("the start moved from %d to %d", a, again)
	}
	if again, _ := ProcessStart(self); again != mine {
		t.Errorf("the start moved from %d to %d", mine, again)
	}
	// One that has ended, but whose parent has not asked how, runs no more.
	one.Process.Kill()
	for try := 0; try < 200; try++ {
		if _, f, ok := stat(uint32(one.Process.Pid)); ok && f[0] == "Z" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, f, ok := stat(uint32(one.Process.Pid)); !ok || f[0] != "Z" {
		t.Fatalf("the ended process is %q", f)
	}
	if at, alive := ProcessStart(uint32(one.Process.Pid)); alive || at != 0 {
		t.Errorf("ended, and still running: %d %v", at, alive)
	}
	one.Wait()
	if _, alive := ProcessStart(uint32(one.Process.Pid)); alive {
		t.Error("gone, and still running")
	}
	if _, alive := ProcessStart(0); alive {
		t.Error("there is no process 0")
	}
}

func TestCommandLine(t *testing.T) {
	cmd := sleeper(t, "a (b) c", nil)
	got, err := CommandLine(uint32(cmd.Process.Pid))
	if err != nil || !slices.Equal(got, []string{cmd.Path, "60"}) {
		t.Errorf("got %q, %v", got, err)
	}
	// Arguments with spaces, line breaks and nothing in them.
	sh := exec.Command("sh", "-c", "sleep 60; true", "", "two words", "a\nb")
	if err := sh.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		exec.Command("pkill", "-P", itoa(uint32(sh.Process.Pid))).Run()
		sh.Process.Kill()
		sh.Wait()
	})
	want := []string{"sh", "-c", "sleep 60; true", "", "two words", "a\nb"}
	for try := 0; try < 200; try++ {
		if got, err = CommandLine(uint32(sh.Process.Pid)); slices.Equal(got, want) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
	mine, err := CommandLine(uint32(os.Getpid()))
	if err != nil || !slices.Equal(mine, os.Args) {
		t.Errorf("this test: %q, %v", mine, err)
	}
	if _, err := CommandLine(0); err == nil {
		t.Error("there is no process 0")
	}
	// One that has ended has none.
	cmd.Process.Kill()
	for try := 0; try < 200; try++ {
		if _, alive := ProcessStart(uint32(cmd.Process.Pid)); !alive {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got, err := CommandLine(uint32(cmd.Process.Pid)); err == nil {
		t.Errorf("ended, and says %q", got)
	}
}

func TestProcessFolderAndImagePath(t *testing.T) {
	cmd := sleeper(t, "in a folder", nil)
	pid := uint32(cmd.Process.Pid)
	if got := ProcessFolder(pid); got != cmd.Dir {
		t.Errorf("folder %q, want %q", got, cmd.Dir)
	}
	if got := ImagePath(pid); got != cmd.Path {
		t.Errorf("program %q, want %q", got, cmd.Path)
	}
	wd, _ := os.Getwd()
	if got := ProcessFolder(uint32(os.Getpid())); got != wd {
		t.Errorf("this test is in %q, want %q", got, wd)
	}
	// Linux lets both be removed under a program, and says so after the name.
	if err := os.Remove(cmd.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cmd.Path); err != nil {
		t.Fatal(err)
	}
	if got := ProcessFolder(pid); got != cmd.Dir {
		t.Errorf("after the folder went: %q, want %q", got, cmd.Dir)
	}
	if got := ImagePath(pid); got != cmd.Path {
		t.Errorf("after the program went: %q, want %q", got, cmd.Path)
	}
	if ProcessFolder(0) != "" || ImagePath(0) != "" {
		t.Error("there is no process 0")
	}
	if ConsoleHost(pid) != 0 {
		t.Error("Linux has no consoles")
	}
}

func TestTerminal(t *testing.T) {
	// A process that leads a new session has no terminal.
	alone := sleeper(t, "alone", &syscall.SysProcAttr{Setsid: true})
	if got := Terminal(uint32(alone.Process.Pid)); got != 0 {
		t.Errorf("without a terminal: %d", got)
	}
	if Terminal(0) != 0 {
		t.Error("there is no process 0")
	}
	// One that this test starts has the terminal of this test, if any.
	mine := Terminal(uint32(os.Getpid()))
	child := sleeper(t, "child", nil)
	if got := Terminal(uint32(child.Process.Pid)); got != mine {
		t.Errorf("the child has terminal %d, this test %d", got, mine)
	}
	tty, err := os.Open("/dev/tty")
	if err == nil {
		tty.Close()
	}
	if (err == nil) != (mine != 0) {
		t.Errorf("terminal %d, and opening /dev/tty says %v", mine, err)
	}
	t.Logf("this test has terminal %d", mine)
}

func TestLockExcludesASecondHolder(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	unlock := Lock("taskmux-test")
	file := filepath.Join(os.TempDir(), "taskmux-test-"+itoa(uint32(os.Getuid()))+".lock")
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the lock is a file of this user alone: %v, %v", st, err)
	}
	// Another name is another lock.
	began := time.Now()
	Lock("taskmux-test-other")()
	if took := time.Since(began); took > 500*time.Millisecond {
		t.Errorf("another name waited %v", took)
	}
	// The second one gets it when the first lets go.
	got := make(chan time.Duration)
	go func() {
		began := time.Now()
		second := Lock("taskmux-test")
		got <- time.Since(began)
		second()
	}()
	select {
	case took := <-got:
		t.Fatalf("two have the lock at once, after %v", took)
	case <-time.After(300 * time.Millisecond):
	}
	unlock()
	select {
	case took := <-got:
		if took < 200*time.Millisecond || took > 1500*time.Millisecond {
			t.Errorf("the second waited %v", took)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the second never got the lock")
	}
	// Nobody waits for ever: after two seconds a holder is taken for stuck.
	unlock = Lock("taskmux-test")
	defer unlock()
	began = time.Now()
	Lock("taskmux-test")()
	if took := time.Since(began); took < 1900*time.Millisecond || took > 4*time.Second {
		t.Errorf("waited %v for a lock that is held", took)
	}
	// Another program does not get it either.
	if _, err := exec.LookPath("flock"); err == nil {
		if out, err := exec.Command("flock", "--nonblock", file, "true").CombinedOutput(); err == nil {
			t.Errorf("another program took the lock that is held: %s", out)
		}
	}
}

func TestHostFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TASKMUX_DATA", "")
	file, err := HostFile()
	if err != nil || file != filepath.Join(home, ".local", "share", "taskmux", "host.json") {
		t.Fatalf("HostFile = %q, %v", file, err)
	}
	if !strings.HasSuffix(filepath.Dir(file), filepath.Dir(".local/share/taskmux/taskmux")) {
		t.Errorf("%q is not beside the helper", file)
	}
	// Without it, this is a plain Linux machine.
	if h, ok := Host(); ok || h != (HostInfo{}) {
		t.Errorf("Host = %+v, %v", h, ok)
	}
	if dir, err := DataDir(); err != nil || dir != filepath.Join(home, ".taskmux") {
		t.Errorf("DataDir = %q, %v", dir, err)
	}
	os.MkdirAll(filepath.Dir(file), 0o700)
	for text, ok := range map[string]bool{
		``: false, `{`: false, `[]`: false, `{}`: false, `{"distro":"Ubuntu","exe":"/mnt/c/t/taskmux.exe"}`: false,
		`{"distro":"Ubuntu","data":"/mnt/c/Users/a/.taskmux/wsl/Ubuntu","exe":"/mnt/c/t/taskmux.exe","mount":"/mnt/","helper":"0123"}`: true,
	} {
		os.WriteFile(file, []byte(text), 0o600)
		h, got := Host()
		if got != ok || !ok && h != (HostInfo{}) {
			t.Errorf("%s: %+v, %v", text, h, got)
		}
		if !ok {
			continue
		}
		if h != (HostInfo{"Ubuntu", "/mnt/c/Users/a/.taskmux/wsl/Ubuntu", "/mnt/c/t/taskmux.exe", "/mnt/", "0123"}) {
			t.Errorf("Host = %+v", h)
		}
		// Reports go to the folder of Windows, and what is the distro's own stays there.
		if dir, err := DataDir(); err != nil || dir != h.Data {
			t.Errorf("DataDir = %q, %v", dir, err)
		}
		if dir, err := LocalDir(); err != nil || dir != filepath.Join(home, ".taskmux") {
			t.Errorf("LocalDir = %q, %v", dir, err)
		}
		t.Setenv("TASKMUX_DATA", "/elsewhere")
		if dir, _ := DataDir(); dir != "/elsewhere" {
			t.Errorf("DataDir = %q, though TASKMUX_DATA says otherwise", dir)
		}
		t.Setenv("TASKMUX_DATA", "")
	}
}
