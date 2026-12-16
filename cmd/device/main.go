package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"niduslabs.dev/device/internal/session"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, session.ErrBusy) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: device serve|call|status|release --device ios:UDID|android:serial")
	}
	command := args[0]
	switch command {
	case "serve", "call", "status", "release":
	default:
		return errors.New("unknown command")
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	device := flags.String("device", "", "ios:UDID or android:serial")
	var owner string
	if command == "serve" {
		flags.StringVar(&owner, "owner", "", "visible owner")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	token := os.Getenv("NIDUS_DEVICE_TOKEN")
	switch command {
	case "serve":
		return session.Serve(*device, owner, token)
	case "call":
		return session.Call(*device, token, os.Stdin, os.Stdout)
	case "status":
		return session.Status(*device, os.Stdout)
	default:
		return session.Release(*device, token, os.Stdout)
	}
}
