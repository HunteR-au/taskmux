package main

import (
	"errors"
	"os"
	"testing"
)

func TestUnknownFlagsFail(t *testing.T) {
	if err := run([]string{"--nope"}); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Error("unknown flags must fail")
	}
}
