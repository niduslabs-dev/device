package main

import (
	"errors"
	"fmt"
	"os"

	"niduslabs.dev/device/internal/session"
)

func main() {
	var err error
	if len(os.Args) < 2 {
		err = errors.New("usage: device serve|call|status|release --device ios:UDID|android:serial")
	} else {
		switch os.Args[1] {
		case "serve":
			err = session.Serve(os.Args[2:])
		case "call":
			err = session.Client(os.Args[2:], true)
		case "status":
			err = session.Client(os.Args[2:], false)
		case "release":
			err = session.Release(os.Args[2:])
		default:
			err = errors.New("unknown command")
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, session.ErrBusy) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}
