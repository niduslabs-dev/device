package ios

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

// fakeSimctl puts an xcrun on PATH that logs its arguments and then runs the script.
func fakeSimctl(t *testing.T, script string) (calls func() string) {
	t.Helper()
	directory := t.TempDir()
	log := filepath.Join(directory, "calls")
	if err := os.WriteFile(filepath.Join(directory, "xcrun"), []byte("#!/bin/sh\nd='"+directory+"'\necho \"$*\" >> \"$d/calls\"\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	return func() string {
		data, _ := os.ReadFile(log)
		return string(data)
	}
}

func TestStopLeavesNothingToReadUntilOpen(t *testing.T) {
	backend, sent := fakeRunner(t)
	backend.device, backend.app = "SIM", "com.example.app"
	calls := fakeSimctl(t, "exit 0")
	result, err := backend.Call(context.Background(), protocol.Command{Op: "stop"})
	if err != nil || result.Text != "Stopped com.example.app" {
		t.Fatalf("%+v, %v", result, err)
	}
	if !strings.Contains(calls(), "simctl terminate SIM com.example.app") {
		t.Fatalf("simctl calls:\n%s", calls())
	}
	for _, op := range []string{"snapshot", "tap", "hold", "fill", "scroll", "swipe", "back", "hide-keyboard"} {
		if _, err := backend.Call(context.Background(), protocol.Command{Op: op}); !errors.Is(err, protocol.ErrNotSent) || !strings.Contains(err.Error(), "Use open") {
			t.Errorf("%s: %v", op, err)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("the runner got %q", <-sent)
	}
	// relaunch still knows which app was opened.
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "relaunch"}); err != nil {
		t.Fatal(err)
	}
	if op := <-sent; op != "open" || backend.app != "com.example.app" {
		t.Fatalf("the runner got %q for %s", op, backend.app)
	}
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "snapshot"}); err != nil {
		t.Fatal(err)
	}
}

func TestStopAnotherAppKeepsTheOpenedOne(t *testing.T) {
	backend, sent := fakeRunner(t)
	backend.app = "com.example.app"
	fakeSimctl(t, "exit 0")
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "stop", App: "com.example.other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "snapshot"}); err != nil {
		t.Fatal(err)
	}
	if op := <-sent; op != "snapshot" {
		t.Fatalf("the runner got %q", op)
	}
}

func TestStopFailures(t *testing.T) {
	for _, test := range []struct {
		name, app, script string
		text, message     string
		notSent           bool
	}{
		{"not running", "com.example.app", `[ "$2" = terminate ] && { echo "found nothing to terminate" >&2; exit 3; }; exit 0`, "com.example.app was not running", "", false},
		{"not installed", "com.example.app", `[ "$2" = terminate ]`, "", "is not installed", true},
		{"nothing opened", "", "exit 0", "", "open an app first, or name one: stop", true},
		{"simctl fails", "com.example.app", `[ "$2" != terminate ]`, "", "stop the app", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			fakeSimctl(t, test.script)
			result, err := new(iosBackend).Call(context.Background(), protocol.Command{Op: "stop", App: test.app})
			if test.message == "" {
				if err != nil || result.Text != test.text {
					t.Fatalf("%+v, %v", result, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.message) || errors.Is(err, protocol.ErrNotSent) != test.notSent {
				t.Fatalf("got %v", err)
			}
		})
	}
}
