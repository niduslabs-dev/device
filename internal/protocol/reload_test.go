package protocol

import (
	"testing"
	"time"
)

// blankScreen is what a backend reads while an app shows nothing: containers without a label.
func blankScreen() Result { return screenOf("other", "", false) }

func TestOpenIntoARunningApp(t *testing.T) {
	const ms = time.Millisecond
	const limit = 2500 * ms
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
		{"a reload", friends, []stage{{300 * ms, friends}, {2100 * ms, blankScreen()}, {0, friends}}, "Friends", "", 2100 * ms, 2900 * ms},
		{"a reload of an app that wasn't printed yet", Result{}, []stage{{2100 * ms, blankScreen()}, {0, friends}}, "Friends", "", 2100 * ms, 2900 * ms},
		{"a reload that never finishes", friends, []stage{{200 * ms, friends}, {0, blankScreen()}}, "", loadingNote, limit, limit + 900*ms},
		{"a reload with a dialog in the middle", friends, []stage{{500 * ms, blankScreen()}, {0, dialog}}, "Allow notifications?", "", 500 * ms, 1800 * ms},
		{"a blank screen that comes back in two parts", friends, []stage{{1500 * ms, blankScreen()}, {1800 * ms, splash}, {3300 * ms, blankScreen()}, {0, friends}}, "Friends", "", 3300 * ms, 4100 * ms},
		{"an app that is always blank", blankScreen(), []stage{{0, blankScreen()}}, "", loadingNote, bareQuiet, limit - 300*ms},
		{"a new screen with only text", friends, []stage{{0, splash}}, "Welcome", loadingNote, bareQuiet, limit - 300*ms},
		{"the same screen with only text", splash, []stage{{0, splash}}, "Welcome", "", bareQuiet, limit - 300*ms},
		{"a link that changes nothing", friends, []stage{{0, friends}}, "Friends", "", unchangedWait, bareQuiet},
		{"another screen", splash, []stage{{0, friends}}, "Friends", "", 0, unchangedWait},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			executor := &Executor{Backend: &startingBackend{stages: test.stages}, blankLimit: limit, screen: test.before}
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

func TestABlankScreenIsWaitedForLongerAfterALink(t *testing.T) {
	executor := &Executor{}
	if link, app := executor.blankWait("app://friends"), executor.blankWait("com.example.app"); link != blankLinkWait || app != blankAppWait || link >= loadTimeout {
		t.Fatalf("a link waits %s and an app %s", link, app)
	}
}

// reloading is a flow's app that goes blank for a while on a link.
func reloading(blank time.Duration) *flowApp {
	friends := place(button("Friends", "", 100), button("Add", "add", 200))
	return &flowApp{screen: friends, do: func(s *flowApp, command Command, _ string) error {
		if command.Op == "open" {
			s.later(200*time.Millisecond, blankScreen().Elements...)
			if blank > 0 {
				s.later(blank, friends...)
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
			if len(response.Elements) != 2 || response.Note != "" || time.Since(start) < 2*time.Second {
				t.Fatalf("after %s the flow printed %+v", time.Since(start), response)
			}
		})
	}
}

func TestAFlowThatEndsOnABlankScreenSaysSo(t *testing.T) {
	executor := &Executor{Backend: reloading(0), blankLimit: time.Second}
	response := executor.Execute(t.Context(), steps(Request{Op: "open", App: "app://friends"}))
	mustWork(t, response)
	if len(response.Elements) != 0 || response.Note != loadingNote {
		t.Fatalf("the flow printed %+v", response)
	}
}
