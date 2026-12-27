package protocol

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

type stage struct {
	until  time.Duration
	screen Result
}

// startingBackend shows one stage after another, timed from the open. The last stage stays.
type startingBackend struct {
	launch time.Duration
	stages []stage
	opened time.Time
	// before is the screen until the open. Without it the first stage is.
	before *Result
}

func (b *startingBackend) Call(_ context.Context, command Command) (Result, error) {
	switch command.Op {
	case "open", "relaunch":
		b.opened = time.Now()
		return Result{Launch: b.launch}, nil
	case "snapshot":
		if b.opened.IsZero() && b.before != nil {
			return *b.before, nil
		}
		for _, stage := range b.stages[:len(b.stages)-1] {
			if time.Since(b.opened) < stage.until {
				return stage.screen, nil
			}
		}
		return b.stages[len(b.stages)-1].screen, nil
	}
	return Result{}, nil
}

func (b *startingBackend) Close() error { return nil }

func screenOf(role, label string, control bool) Result {
	return Result{Elements: []Element{{Role: role, Label: label, Blocks: control, X: 10, Y: 10, Width: 100, Height: 40}}}
}

func TestFirstScreenAfterOpenIsTheAppsOwn(t *testing.T) {
	home := screenOf("button", "Phone", true)
	home.Foreign = true
	splash := screenOf("image", "Application icon", false)
	app := screenOf("button", "Friends", true)
	const ms = time.Millisecond
	tests := []struct {
		name   string
		launch time.Duration
		stages []stage
	}{
		{"the home screen is still up", 0, []stage{{500 * ms, home}, {0, app}}},
		{"a splash holds still", 100 * ms, []stage{{700 * ms, splash}, {0, app}}},
		{"nothing readable yet", 100 * ms, []stage{{700 * ms, Result{}}, {0, app}}},
		{"controls that are replaced before they have held still", 800 * ms, []stage{
			{500 * ms, screenOf("button", "Pick a server", true)}, {1000 * ms, screenOf("text", "Bundling", false)}, {0, app},
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			executor := &Executor{Backend: &startingBackend{launch: test.launch, stages: test.stages}}
			response := executor.Execute(context.Background(), Request{Op: "open", App: "app"})
			if response.Failure != nil || len(response.Elements) != 1 || response.Elements[0].Label != "Friends" || response.Note != "" {
				t.Fatalf("open printed %+v", response)
			}
		})
	}
}

func TestFirstScreenOfARunningAppIsNotWaitedFor(t *testing.T) {
	executor := &Executor{Backend: &startingBackend{stages: []stage{{0, screenOf("button", "Friends", true)}}}}
	start := time.Now()
	response := executor.Execute(context.Background(), Request{Op: "open", App: "app"})
	if response.Failure != nil || time.Since(start) >= unchangedWait {
		t.Fatalf("open of a ready app took %s: %+v", time.Since(start), response)
	}
}

func TestFirstScreenIsPrintedAtTheDeadline(t *testing.T) {
	executor := &Executor{loadLimit: 500 * time.Millisecond, Backend: &startingBackend{
		launch: 100 * time.Millisecond, stages: []stage{{0, screenOf("text", "Bundling", false)}},
	}}
	response := executor.Execute(context.Background(), Request{Op: "relaunch"})
	if response.Failure != nil || len(response.Elements) != 1 || response.Elements[0].Label != "Bundling" {
		t.Fatalf("relaunch printed %+v", response)
	}
	if response.Note == "" {
		t.Fatal("nothing said the app may still be loading")
	}
}

// expoLauncher is the launcher's page as both platforms read it, with one of its controls.
func expoLauncher(server string) Result {
	return Result{Elements: []Element{
		{Role: "text", Label: "Development Build", X: 10, Y: 10, Width: 100, Height: 40},
		{Role: "text", Label: "DEVELOPMENT SERVERS", X: 10, Y: 60, Width: 100, Height: 40},
		{Role: "button", Label: server, Blocks: true, X: 10, Y: 110, Width: 100, Height: 40},
	}}
}

func TestExpoLauncherCountsAsLoadingInAStartingApp(t *testing.T) {
	const ms = time.Millisecond
	app := screenOf("button", "Friends", true)
	dialog := screenOf(systemDialogRole, "Allow notifications?", false)
	home := screenOf("button", "Phone", true)
	home.Foreign, home.App = true, "com.example.home"
	tests := []struct {
		name   string
		launch time.Duration
		stages []stage
		label  string
		note   string
	}{
		{"then the app", 100 * ms, []stage{{800 * ms, expoLauncher("Splito")}, {1100 * ms, screenOf("text", "Bundling 9%…", false)}, {0, app}}, "Friends", ""},
		{"it changes and stays", 100 * ms, []stage{{500 * ms, expoLauncher("Searching")}, {0, expoLauncher("Splito")}}, "Development Build", launcherNote},
		{"in an app that was running", 0, []stage{{0, expoLauncher("Splito")}}, "Development Build", ""},
		{"a dialog over it", 100 * ms, []stage{{300 * ms, expoLauncher("Splito")}, {0, dialog}}, "Allow notifications?", ""},
		{"a first screen that is soon replaced", 400 * ms, []stage{{300 * ms, screenOf("button", "Sign in", true)}, {0, app}}, "Friends", ""},
		{"another app in front", 100 * ms, []stage{{0, home}}, "Phone", "The app that was opened is not in front, com.example.home is. " + loadingNote},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			executor := &Executor{loadLimit: 4 * time.Second, launcherLimit: 1200 * ms, Backend: &startingBackend{launch: test.launch, stages: test.stages}}
			start := time.Now()
			response := executor.Execute(context.Background(), Request{Op: "relaunch", App: "app://x", Link: true})
			if response.Failure != nil || len(response.Elements) == 0 || response.Elements[0].Label != test.label || response.Note != test.note {
				t.Fatalf("relaunch printed %+v", response)
			}
			if test.note == launcherNote && (time.Since(start) < 1200*ms || time.Since(start) > 3*time.Second) {
				t.Fatalf("the launcher was printed after %s", time.Since(start))
			}
		})
	}
}

// awayBackend starts an app that can't be read, because another one is in front.
type awayBackend struct{}

func (awayBackend) Call(_ context.Context, command Command) (Result, error) {
	if command.Op == "snapshot" {
		return Result{}, fmt.Errorf("%w: %s", ErrNotSent, notInFront)
	}
	return Result{Launch: LaunchQuiet}, nil
}

func (awayBackend) Close() error { return nil }

func TestAnAppThatIsNotInFrontIsSaid(t *testing.T) {
	executor := &Executor{loadLimit: 300 * time.Millisecond, Backend: awayBackend{}}
	response := executor.Execute(context.Background(), Request{Op: "relaunch"})
	if response.Failure == nil || response.Failure.Code != "screen_unread" || !strings.Contains(response.Failure.Message, "not in front") || strings.Contains(response.Failure.Message, "nothing was sent") {
		t.Fatalf("got %+v", response.Failure)
	}
}

func TestARelaunchSaysThatItHasALink(t *testing.T) {
	for _, test := range []struct {
		request Request
		valid   bool
	}{
		{Request{Op: "relaunch"}, true},
		{Request{Op: "relaunch", App: "com.example.app"}, true},
		{Request{Op: "relaunch", App: "app://x", Link: true}, true},
		{Request{Op: "relaunch", App: "app://x"}, false},
		{Request{Op: "relaunch", App: "com.example.app", Link: true}, false},
		{Request{Op: "open", App: "app://x"}, true},
		{Request{Op: "open", App: "app://x", Link: true}, false},
	} {
		if err := test.request.Validate(); (err == nil) != test.valid {
			t.Errorf("%+v: %v", test.request, err)
		}
	}
}
