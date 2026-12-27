package protocol

import (
	"testing"
	"time"
)

// blankScreen is what a backend reads while an app shows nothing: containers without a label.
func blankScreen() Result { return screenOf("other", "", false) }

func TestOpenIntoARunningApp(t *testing.T) {
	const ms = time.Millisecond
	const limit = 5 * time.Second
	friends := screenOf("button", "Friends", true)
	splash := screenOf("text", "Welcome", false)
	dialog := screenOf(systemDialogRole, "Allow notifications?", false)
	tests := []struct {
		name     string
		before   Result
		stages   []stage
		label    string
		note     string
		min, max time.Duration
	}{
		{"a reload", friends, []stage{{300 * ms, friends}, {2100 * ms, blankScreen()}, {0, friends}}, "Friends", "", 2100 * ms, 3300 * ms},
		{"a reload of an app that wasn't printed yet", Result{}, []stage{{2100 * ms, blankScreen()}, {0, friends}}, "Friends", "", 2100 * ms, 3300 * ms},
		{"a reload that never finishes", friends, []stage{{200 * ms, friends}, {0, blankScreen()}}, "", loadingNote, limit, limit + 900*ms},
		{"a reload with a dialog in the middle", friends, []stage{{500 * ms, blankScreen()}, {0, dialog}}, "Allow notifications?", "", 500 * ms, 1800 * ms},
		{"a reload with a splash of text that holds still", friends, []stage{{2000 * ms, blankScreen()}, {4000 * ms, splash}, {0, friends}}, "Friends", "", 4000 * ms, limit},
		{"a reload that stops at a text", friends, []stage{{2000 * ms, blankScreen()}, {0, splash}}, "Welcome", loadingNote, limit, limit + 900*ms},
		{"a short blank moment and then only text", friends, []stage{{500 * ms, blankScreen()}, {0, splash}}, "Welcome", loadingNote, 2000 * ms, 2800 * ms},
		{"an app that is always blank", blankScreen(), []stage{{0, blankScreen()}}, "", loadingNote, bareQuiet, 2200 * ms},
		{"a new screen with only text", friends, []stage{{0, splash}}, "Welcome", loadingNote, bareQuiet, 2200 * ms},
		{"the same screen with only text", splash, []stage{{0, splash}}, "Welcome", sameNote, bareQuiet, 2200 * ms},
		{"a link that changes nothing", friends, []stage{{0, friends}}, "Friends", sameNote, unchangedWait, bareQuiet},
		{"another screen", splash, []stage{{0, friends}}, "Friends", "", 0, unchangedWait},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			executor := &Executor{Backend: &startingBackend{stages: test.stages, before: &test.before}, loadLimit: limit, screen: test.before}
			start := time.Now()
			response := executor.Execute(t.Context(), Request{Op: "open", App: "app://friends"})
			took := time.Since(start)
			label := ""
			if len(response.Elements) > 0 {
				label = response.Elements[0].Label
			}
			if response.Failure != nil || label != test.label || response.Note != test.note {
				t.Fatalf("open printed %+v", response)
			}
			if took < test.min || took > test.max {
				t.Fatalf("open took %s, want %s to %s", took, test.min, test.max)
			}
		})
	}
}

func TestABlankAppOpenedByNameIsNotWaitedForLong(t *testing.T) {
	executor := &Executor{Backend: &startingBackend{stages: []stage{{0, blankScreen()}}}, screen: screenOf("button", "Friends", true)}
	start := time.Now()
	response := executor.Execute(t.Context(), Request{Op: "open", App: "com.example.game"})
	if took := time.Since(start); response.Failure != nil || response.Note != loadingNote || took < blankAppWait || took > blankAppWait+time.Second {
		t.Fatalf("after %s open printed %+v", took, response)
	}
}

// reloading is a flow's app that goes blank for a while on a link.
func reloading(blank time.Duration) *flowApp {
	friends := place(button("Friends", "", 100), button("Add", "add", 200))
	return &flowApp{screen: friends, do: func(s *flowApp, command Command, _ string) error {
		if command.Op == "open" {
			s.later(200*time.Millisecond, blankScreen().Elements...)
			if blank > 0 {
				s.later(blank, at("text", "Welcome", "", 100))
				s.later(blank+time.Second, friends...)
			}
		}
		return nil
	}}
}

func TestAFlowWaitsForAnAppThatReloads(t *testing.T) {
	link := Request{Op: "open", App: "app://friends"}
	for _, test := range []struct {
		name  string
		steps []Request
		log   []string
	}{
		{"as its last step", []Request{link}, []string{"open"}},
		{"then taps", []Request{link, tap("Add")}, []string{"open", "tap add"}},
		{"then goes back", []Request{link, {Op: "back"}}, []string{"open", "back"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := reloading(2 * time.Second)
			start := time.Now()
			response := play(t, s, test.steps...)
			mustWork(t, response)
			mustLog(t, s, test.log...)
			if len(response.Elements) != 2 || response.Note != "" || time.Since(start) < 3*time.Second {
				t.Fatalf("after %s the flow printed %+v", time.Since(start), response)
			}
		})
	}
}

func TestAFlowThatEndsOnABlankScreenSaysSo(t *testing.T) {
	executor := &Executor{Backend: reloading(0), loadLimit: 2 * time.Second}
	response := executor.Execute(t.Context(), steps(Request{Op: "open", App: "app://friends"}))
	mustWork(t, response)
	if len(response.Elements) != 0 || response.Note != loadingNote {
		t.Fatalf("the flow printed %+v", response)
	}
}

func TestOpenByNameSaysNothingAboutTheSameScreen(t *testing.T) {
	friends := screenOf("button", "Friends", true)
	executor := &Executor{Backend: &startingBackend{stages: []stage{{0, friends}}}, screen: friends}
	if response := executor.Execute(t.Context(), Request{Op: "open", App: "com.example.app"}); response.Failure != nil || response.Note != "" {
		t.Fatalf("open printed %+v", response)
	}
}

func TestAFlowSaysOnTheLineOfALinkThatNothingChanged(t *testing.T) {
	link, name := Request{Op: "open", App: "app://friends"}, Request{Op: "open", App: "com.example.app"}
	wait := Request{Op: "wait", Label: "Add", Timeout: 8 * time.Second}
	still := func() *flowApp { return &flowApp{screen: place(button("Friends", "", 100), button("Add", "add", 200))} }
	for _, test := range []struct {
		name  string
		app   *flowApp
		steps []Request
		note  string
	}{
		{"a link as the last step", still(), []Request{link}, sameNote},
		{"a link and a wait for what was there", still(), []Request{link, wait}, sameNote},
		{"an app's name", still(), []Request{name}, ""},
		{"a link that reloads", reloading(2 * time.Second), []Request{link, wait}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			response := play(t, test.app, test.steps...)
			mustWork(t, response)
			if response.Note != "" || response.Flow.Steps[0].Note != test.note || response.Flow.Steps[0].Failed {
				t.Fatalf("the flow printed %+v with the note %q", response.Flow.Steps, response.Note)
			}
			for _, step := range response.Flow.Steps[1:] {
				if step.Note != "" {
					t.Fatalf("the note is on another step: %+v", step)
				}
			}
		})
	}
}

func TestALinkIsComparedWithTheScreenJustBeforeIt(t *testing.T) {
	now := screenOf("button", "Friends", true)
	for _, printed := range []Result{{}, screenOf("button", "Loading", true)} {
		executor := &Executor{Backend: &startingBackend{stages: []stage{{0, now}}, before: &now}, screen: printed}
		if response := executor.Execute(t.Context(), Request{Op: "open", App: "app://friends"}); response.Failure != nil || response.Note != sameNote {
			t.Fatalf("open printed %+v", response)
		}
	}
}
