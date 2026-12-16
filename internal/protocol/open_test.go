package protocol

import (
	"context"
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
}

func (b *startingBackend) Call(_ context.Context, command Command) (Result, error) {
	switch command.Op {
	case "open", "relaunch":
		b.opened = time.Now()
		return Result{Launch: b.launch}, nil
	case "snapshot":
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
