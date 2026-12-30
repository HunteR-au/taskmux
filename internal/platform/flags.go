package platform

import (
	"flag"
	"strings"
)

func NewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("taskmux", flag.ContinueOnError)
	fs.SetOutput(new(strings.Builder)) // main prints errors and usage
	return fs
}
