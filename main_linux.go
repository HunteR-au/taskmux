// Command taskmux, built for Linux, is the helper that taskmux.exe keeps in
// each distro of WSL. It reports for the agents there and answers questions
// about the distro; everything else it hands to taskmux.exe.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/inside"
	"taskmux/internal/agent/report"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "taskmux:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "report":
		return report.RunReport(args[1:], os.Stdin)
	case "setup":
		return connect.RunSetup(args[1:])
	case "snapshot":
		return json.NewEncoder(os.Stdout).Encode(inside.Snapshot(context.Background()))
	case "pane": // taskmux new starts an agent in this distro
		return inside.RunPane(args[1:])
	case "host": // taskmux.exe says where it is
		return inside.SetHost(os.Stdin)
	}
	return inside.ToWindows(args)
}
