package main

import (
	"os"

	"niduslabs.dev/device/internal/session"
)

const (
	exitFailed = 1
	exitBusy   = 3
)

func main() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == session.RunnerArgument {
		if session.RunDetached() != nil {
			os.Exit(exitFailed)
		}
		return
	}
	os.Exit(run(args, os.Stdout, os.Stderr))
}
