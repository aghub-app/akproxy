package main

import (
	"os"

	"akproxy/internal/cli"
)

func main() {
	err := cli.Execute(os.Stdout, os.Stderr, os.Args[1:])
	os.Exit(cli.ExitCode(err))
}
