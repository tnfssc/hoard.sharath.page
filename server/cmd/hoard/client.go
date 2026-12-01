package main

import (
	"os"

	"hoard.sharath.page/server/internal/cli"
)

// isClientCommand reports whether cmd is one of the client subcommands
// (login, deploy, apps, ...), which talk to a hoard server over its API.
func isClientCommand(cmd string) bool {
	return cli.Commands[cmd] || cmd == "--help" || cmd == "-h"
}

// runClient runs a client subcommand and returns its exit code.
func runClient(args []string) int {
	return cli.Main(args, cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Version: version})
}
