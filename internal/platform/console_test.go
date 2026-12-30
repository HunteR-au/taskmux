package platform_test

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"taskmux/internal/platform"
)

func TestConsoleHost(t *testing.T) {
	// A child in our console has the same host; one without a window does not.
	run := func(quiet bool) uint32 {
		cmd := exec.Command("ping", "-n", "3", "127.0.0.1")
		if quiet {
			cmd = platform.QuietCommand(t.Context(), "ping", "-n", "3", "127.0.0.1")
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Wait()
		defer cmd.Process.Kill()
		time.Sleep(200 * time.Millisecond)
		return platform.ConsoleHost(uint32(cmd.Process.Pid))
	}
	own := platform.ConsoleHost(uint32(os.Getpid()))
	if own == 0 {
		t.Skip("no console here")
	}
	if got := run(false); got != own {
		t.Errorf("shared console: %d, want %d", got, own)
	}
	if got := run(true); got == own {
		t.Error("a program without a window is not in our pane")
	}
}
