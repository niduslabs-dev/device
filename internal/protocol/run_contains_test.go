package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func tapWith(text string) Request { return Request{Op: "tap", Label: text, Contains: true} }

// missedWith is what a step says at the end of its time when the screen has no target for it.
func missedWith(t *testing.T, text string, screen Result) string {
	t.Helper()
	executor := &Executor{Backend: funcBackend(func(Command) (Result, error) { return screen, nil })}
	f := &flowRun{Executor: executor, ctx: t.Context(), stop: t.Context()}
	if _, ok := f.targets(screen, tapWith(text), []string{text}); ok {
		t.Fatalf("%q found a target", text)
	}
	return f.notFound(tapWith(text), []string{text}, sight{screen: screen, read: true}).Failure.Message
}

func TestContainsTapsTheOneControlWithTheText(t *testing.T) {
	t.Parallel()
	row := button("Krrish,\u00a0pays you  ₹4,165.04, across 4 groups", "row", 100)
	screen := place(at("text", "Krrish", "", 40), row, button("Rudy, you owe ₹20", "rudy", 200), button("krrish", "small", 300))
	s := &flowApp{screen: screen}
	mustWork(t, play(t, s, tapWith("Krrish, pays\u202fyou ₹4,165"), Request{Op: "hold", Label: "Krrish", Contains: true}))
	mustLog(t, s, "tap row", "hold row")
}

func TestContainsWithTwoMatches(t *testing.T) {
	t.Parallel()
	exact, partial := button("Krrish", "exact", 100), button("Krrish Shah, settled up", "partial", 200)
	s := &flowApp{screen: place(exact, partial)}
	s.later(500*time.Millisecond, place(partial)...)
	mustWork(t, play(t, s, tapWith("Krrish")))
	mustLog(t, s, "tap partial")

	t.Run("for good", func(t *testing.T) {
		t.Parallel()
		s := &flowApp{screen: place(exact, partial)}
		response := play(t, s, tapWith("Krrish"), tap("Other"))
		mustFail(t, response, "not_sent", `"Krrish" is in the labels of 2 controls, so nothing was sent: "Krrish" and "Krrish Shah, settled up".`)
		mustLog(t, s)
		if len(response.Flow.Steps) != 1 || len(response.Elements) != 2 {
			t.Errorf("%+v", response)
		}
	})
	t.Run("names three", func(t *testing.T) {
		t.Parallel()
		screen := Result{FrameUnit: "point", Elements: place(button("A 1", "", 0), button("A 2", "", 50), button("A 3", "", 100), button("A 4", "", 150), button("A 5", "", 200))}
		if message := missedWith(t, "A", screen); !strings.Contains(message, `5 controls, so nothing was sent: "A 1", "A 2", "A 3" and 2 more.`) {
			t.Error(message)
		}
	})
	t.Run("a list that is still filling", func(t *testing.T) {
		t.Parallel()
		s := &flowApp{screen: place(append(filler("First"), button("Friends", "", 100))...)}
		s.do = func(s *flowApp, _ Command, _ string) error {
			s.later(0, place(exact)...)
			s.later(120*time.Millisecond, place(exact, partial)...)
			return nil
		}
		mustFail(t, play(t, s, tap("Friends"), tapWith("Krrish")), "not_sent", "2 controls")
		mustLog(t, s, "tap Friends")
	})
}

// A row and what is inside it are one control only when both have the same label.
func TestContainsWithNestedControls(t *testing.T) {
	t.Parallel()
	row := Element{Role: "button", Label: "Krrish, pays you", ID: "row", Y: 100, Width: 300, Height: 60, Order: 1, End: 3, Blocks: true}
	inside := Element{Role: "button", Label: "Krrish, pays you", ID: "inside", X: 10, Y: 110, Width: 100, Height: 40, Order: 2, End: 2, Blocks: true}
	name := Element{Role: "text", Label: "Krrish", X: 120, Y: 110, Width: 100, Height: 40, Order: 3, End: 3}
	found := controlsWith(compact([]Element{row, inside, name}), Result{Elements: []Element{row, inside, name}}, "Krrish")
	if len(found) != 1 || found[0].ID != "row" {
		t.Errorf("%+v", found)
	}
	inside.Label = "Remind Krrish"
	if message := missedWith(t, "Krrish", Result{FrameUnit: "point", Elements: []Element{row, inside, name}}); !strings.Contains(message, `"Krrish, pays you" and "Remind Krrish"`) {
		t.Error(message)
	}
}

// The old screen has the text in another label, so its row is old too.
func TestContainsDoesNotTapTheOldScreen(t *testing.T) {
	t.Parallel()
	for name, was := range map[string]Element{
		"another amount": button("Krrish, pays you ₹4,165.04", "old", 100),
		"plain text":     at("text", "Split with Krrish", "", 100),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			first := append(filler("First"), was, button("Save", "save", 200))
			half := place(append(slices.Clone(first), at("text", "Saving", "", 300))...)
			if was.Role == "text" {
				// The outgoing screen turns its text into a control for a moment.
				half = place(append(filler("First"), button("Krrish leaving", "old", 100), at("text", "Saving", "", 300))...)
			}
			s := &flowApp{screen: place(first...)}
			s.do = func(s *flowApp, _ Command, hit string) error {
				if hit == "save" {
					s.later(50*time.Millisecond, half...)
					s.later(800*time.Millisecond, place(append(filler("Second"), button("Krrish, pays you ₹4,180.04", "new", 100))...)...)
				}
				return nil
			}
			mustWork(t, play(t, s, tap("Save"), tapWith("Krrish")))
			mustLog(t, s, "tap save", "tap new")
		})
	}
}

func TestContainsLeavesOutTheKeyboard(t *testing.T) {
	t.Parallel()
	row := Element{Role: "button", Label: "Krrish, pays you", ID: "row", Y: 100, Width: 300, Height: 50, Order: 1, End: 1, Blocks: true}
	bar := Element{Role: "other", Label: typingPredictions, Y: 460, Width: 400, Height: 40, Order: 2, End: 3}
	word := Element{Role: "other", Label: "Krrish", Y: 460, Width: 100, Height: 40, Order: 3, End: 3, Blocks: true}
	keyboard := Element{Role: keyboardRole, Y: 500, Width: 400, Height: 300, Order: 4, End: 5}
	key := Element{Role: "button", Label: "Search", X: 300, Y: 740, Width: 90, Height: 40, Order: 5, End: 5, Blocks: true}
	near := Element{Role: "button", Label: "Krrish near", X: 200, Y: 470, Width: 90, Height: 30, Order: 6, End: 6, Blocks: true}
	s := &flowApp{screen: []Element{row, bar, word, keyboard, key}}
	mustWork(t, play(t, s, tapWith("Krrish")))
	mustLog(t, s, "tap row")

	for text, screen := range map[string][]Element{
		"Krr":    {bar, word, keyboard, key},
		"Sear":   {row, bar, word, keyboard, key},
		"Krrish": {bar, word, keyboard, key},
		"near":   {keyboard, key, near},
	} {
		if message := missedWith(t, text, Result{FrameUnit: "point", Elements: screen}); !strings.Contains(message, "It leaves out plain text, password fields, the keyboard") {
			t.Errorf("%s: %s", text, message)
		}
	}
	if message := missedWith(t, "Krrish", Result{FrameUnit: "point", Elements: []Element{row, keyboard, key, near}}); !strings.Contains(message, "2 controls") {
		t.Error(message)
	}
}

// Android leaves its keys out of the screen. Part of a label never asks for them.
func TestContainsNeverReadsAndroidsKeys(t *testing.T) {
	t.Parallel()
	reads := 0
	var sent []Command
	backend := keyedBackend{reads: &reads, keyboard: Keyboard{Editable: true, Letters: true, Keys: []Element{{Role: "key", Label: "Krrish", Y: 1250, Width: 100, Height: 50, Blocks: true}}}}
	backend.funcBackend = func(command Command) (Result, error) {
		if command.Op != "snapshot" {
			sent = append(sent, command)
		}
		return Result{FrameUnit: "px", Elements: []Element{
			{Role: "checkbox", Label: "Krrish, friend", Y: 100, Width: 100, Height: 100, Order: 1, End: 1, Blocks: true},
			{Role: keyboardRole, Y: 1200, Width: 1000, Height: 800, Order: 90, End: 90},
		}}, nil
	}
	mustWork(t, (&Executor{Backend: backend}).Execute(t.Context(), steps(tapWith("Krrish"))))
	if len(sent) != 1 || sent[0].Op != "tap" || sent[0].Y != 150 || reads != 0 {
		t.Errorf("sent %+v after %d reads of the keys", sent, reads)
	}
}

func TestContainsLeavesOutValuesAndPasswordFields(t *testing.T) {
	t.Parallel()
	field := at("text-field", "Note", "", 100)
	field.Value = "Dinner with Krrish"
	password := at("secure-text-field", "Password for Krrish", "", 200)
	shown := at("button", "hunter2", "", 200)
	screen := Result{FrameUnit: "point", Elements: place(field, password, shown)}
	for text, want := range map[string]string{
		"Dinner":   "no control with",
		"hunter":   "no control with",
		"Password": "It leaves out plain text, password fields",
	} {
		if message := missedWith(t, text, screen); !strings.Contains(message, want) || strings.Contains(message, "hunter2") {
			t.Errorf("%s: %s", text, message)
		}
	}
	if anyWith(screen.Elements, screen.Elements, "hunter") {
		t.Error("what a password field holds was compared")
	}
}

func TestContainsWithACutOffRow(t *testing.T) {
	t.Parallel()
	hidden := button("Krrish, pays you", "row", 100)
	hidden.Seen = Seen{X: 20, Y: 138, Width: 100, Height: 2, Cut: "top"}
	s := &flowApp{screen: place(hidden)}
	s.later(400*time.Millisecond, place(button("Krrish, pays you", "row", 200))...)
	mustWork(t, play(t, s, tapWith("Krrish")))
	mustLog(t, s, "tap row")

	if message := missedWith(t, "Krrish", Result{FrameUnit: "point", Elements: place(hidden)}); !strings.Contains(message, `"Krrish, pays you" is cut off by the list it is in`) {
		t.Error(message)
	}
	// A row that can't be touched still makes the text fit two.
	if message := missedWith(t, "Krrish", Result{FrameUnit: "point", Elements: place(hidden, button("Krrish Shah", "", 300))}); !strings.Contains(message, "2 controls") {
		t.Error(message)
	}
}

// Part of a label could answer a dialog that nobody expected.
func TestContainsNeverAnswersASystemDialog(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(Element{Role: systemDialogRole, Label: "Keep tracking?", Width: 300, Height: 300}, button("Keep Only While Using", "", 100), button("Not now", "", 200))}
	mustFail(t, play(t, s, tapWith("Keep")), "not_sent", "--contains doesn't work for those")
	mustLog(t, s)
}

func TestContainsInTheTrail(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("Krrish, pays you", "", 100))}
	executor := &Executor{Backend: s, Observe: true}
	var done []StepDone
	executor.OnStep = func(step StepDone) { done = append(done, step) }
	mustFail(t, executor.Execute(t.Context(), steps(tapWith("Krrish"), tapWith("hunter2"))), "not_sent", `no control with "hunter2" in its label`)
	if len(done) != 2 || done[0].Request.Ref == "" || done[0].Request.Label != "" || done[0].Request.Contains || done[1].Request.Label != "" || done[1].Request.Ref != "" {
		t.Errorf("%+v", done)
	}
}

func TestContainsIsOnlyForATapOrHoldInAFlow(t *testing.T) {
	t.Parallel()
	for _, request := range []Request{tapWith("Krrish"), {Op: "hold", Label: "Krrish", Contains: true}, {Op: "wait", Label: "570", Contains: true}} {
		if err := steps(request).Validate(); err != nil {
			t.Errorf("%s: %v", request.Op, err)
		}
	}
	for _, request := range []Request{{Op: "type", Label: "Name", Text: "hunter2", Contains: true}, {Op: "taps", Targets: []string{"4"}, Gap: DefaultGap, Contains: true}, {Op: "back", Contains: true}, tapWith("e5"), tapWith(" ")} {
		if err := steps(request).Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", request.Op, err)
		}
	}
	// Outside a flow a tap has a ref. This is also what makes a runner from before this refuse the flow.
	if err := (Request{Op: "tap", Ref: "e5", Contains: true}).Validate(); err == nil {
		t.Error("a tap on a ref took --contains")
	}
}
