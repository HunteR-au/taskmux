package platform_test

import (
	"context"
	"testing"
	"time"

	"taskmux/internal/platform"
)

// A program behind a .cmd file runs under cmd.exe. The time limit ends
// cmd.exe, and the program goes on with our pipe open.
func TestCommandDoesNotWaitForWhatItStarted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	began := time.Now()
	_, err := platform.QuietCommand(ctx, "cmd", "/c", "ping", "-n", "15", "127.0.0.1").Output()
	if took := time.Since(began); err == nil || took > 8*time.Second {
		t.Errorf("took %v, err = %v", took.Round(time.Second), err)
	}
}
