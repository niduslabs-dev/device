package protocol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// flowApp is an app that a flow drives. A tap calls onTap with what was really under the finger, and later
// changes the screen after a delay, the way an app does.
type flowApp struct {
	mu     sync.Mutex
	screen []Element
	// next are the screens still to come, in order.
	next []change
	log  []string
	do   func(s *flowApp, command Command, hit string) error
	// lag is how long an action takes to reach the app.
	lag time.Duration
	// quick is whether the last read was a quick one.
	quick bool
}

type change struct {
	at     time.Time
	screen []Element
}

// later shows a screen after a delay. The caller holds mu, as onTap does.
func (s *flowApp) later(delay time.Duration, screen ...Element) {
	s.next = append(s.next, change{time.Now().Add(delay), screen})
}

func (s *flowApp) now() []Element {
	for len(s.next) > 0 && !time.Now().Before(s.next[0].at) {
		s.screen, s.next = s.next[0].screen, s.next[1:]
	}
	return s.screen
}

// hit is the id of the topmost control at the point, or else its label.
func (s *flowApp) hit(x, y int) string {
	hit := "nothing"
	for _, element := range s.now() {
		if element.Blocks && element.containsPoint(x, y) {
			hit = element.Label
			if element.ID != "" {
				hit = element.ID
			}
		}
	}
	return hit
}

func (s *flowApp) Call(ctx context.Context, command Command) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if command.Op == "snapshot" {
		s.quick = command.Quick
		return Result{Elements: slices.Clone(s.now()), FrameUnit: "point", Height: 800}, nil
	}
	if s.lag > 0 {
		s.mu.Unlock()
		time.Sleep(s.lag)
		s.mu.Lock()
	}
	var hits []string
	switch command.Op {
	case "taps":
		for _, tap := range command.Taps {
			hits = append(hits, s.hit(tap.X, tap.Y))
		}
	case "tap", "hold", "fill":
		hits = []string{s.hit(command.X, command.Y)}
	}
	hit := strings.Join(hits, " ")
	s.log = append(s.log, strings.TrimSpace(command.Op+" "+hit))
	if s.do != nil {
		return Result{Path: command.Path}, s.do(s, command, hit)
	}
	return Result{Path: command.Path}, nil
}

func (s *flowApp) Close() error { return nil }

// place gives elements their paint order.
func place(elements ...Element) []Element {
	for index := range elements {
		elements[index].Order, elements[index].End = index+1, index+1
	}
	return elements
}

func at(role, label, id string, y int) Element {
	return Element{Role: role, Label: label, ID: id, X: 20, Y: y, Width: 100, Height: 40, Blocks: role != "text"}
}

func button(label, id string, y int) Element { return at("button", label, id, y) }

func filler(name string) []Element {
	var out []Element
	for index := range 4 {
		out = append(out, at("text", fmt.Sprintf("%s %d", name, index), "", 400+50*index))
	}
	return out
}

func steps(requests ...Request) Request {
	flow := Request{Op: "run"}
	for index, request := range requests {
		if request.Op == "wait" && request.Timeout == 0 {
			request.Timeout = 3 * time.Second
		}
		flow.Steps = append(flow.Steps, FlowStep{Line: index + 1, Request: request})
	}
	return flow
}

func tap(label string) Request { return Request{Op: "tap", Label: label} }

func play(t *testing.T, s *flowApp, requests ...Request) Response {
	t.Helper()
	flow := steps(requests...)
	if err := flow.Validate(); err != nil {
		t.Fatal(err)
	}
	return (&Executor{Backend: s}).Execute(t.Context(), flow)
}

func mustLog(t *testing.T, s *flowApp, want ...string) {
	t.Helper()
	if !slices.Equal(s.log, want) {
		t.Errorf("the app got %q, want %q", s.log, want)
	}
}

func mustFail(t *testing.T, response Response, code, message string) {
	t.Helper()
	if response.Failure == nil || response.Failure.Code != code || !strings.Contains(response.Failure.Message, message) {
		t.Fatalf("got %+v, want %s: %s", response.Failure, code, message)
	}
	if strings.Contains(response.Failure.Message, "ref") {
		t.Errorf("a flow has no refs: %s", response.Failure.Message)
	}
}

func mustWork(t *testing.T, response Response) {
	t.Helper()
	if response.Failure != nil {
		t.Fatalf("%+v", response.Failure)
	}
}

// The second Save must not hit the first screen's, however late and in whatever way the app reacts.
func TestSameLabelOnTwoScreensInARow(t *testing.T) {
	t.Parallel()
	first := place(append(filler("First"), button("Save", "save1", 100))...)
	second := place(append(filler("Second"), button("Save", "save2", 100))...)
	both := place(slices.Concat(filler("First"), []Element{button("Save", "save1", 100)}, filler("Second"))...)
	twice := place(slices.Concat(first, second)...)
	busy := place(append(filler("First"), button("Save", "save1", 100), at("text", "Saving", "", 200))...)
	for name, react := range map[string]func(s *flowApp){
		"at once":              func(s *flowApp) { s.later(0, second...) },
		"late":                 func(s *flowApp) { s.later(800*time.Millisecond, second...) },
		"old one still there":  func(s *flowApp) { s.later(100*time.Millisecond, both...); s.later(600*time.Millisecond, second...) },
		"both for a while":     func(s *flowApp) { s.later(0, twice...); s.later(500*time.Millisecond, second...) },
		"busy sign, then late": func(s *flowApp) { s.later(50*time.Millisecond, busy...); s.later(800*time.Millisecond, second...) },
		"nothing for a moment": func(s *flowApp) { s.later(50 * time.Millisecond); s.later(400*time.Millisecond, second...) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &flowApp{screen: first, do: func(s *flowApp, _ Command, hit string) error {
				if hit == "save1" {
					react(s)
				}
				return nil
			}}
			mustWork(t, play(t, s, tap("Save"), tap("Save")))
			mustLog(t, s, "tap save1", "tap save2")
		})
	}
}

func TestANewScreenIsActedOnBeforeItSettles(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(append(filler("First"), button("Next", "", 100))...)}
	s.do = func(s *flowApp, _ Command, hit string) error {
		if hit == "Next" {
			// A counter that never stops, which an ordinary call would wait for.
			for tick := range 200 {
				s.later(time.Duration(tick)*40*time.Millisecond, place(append(filler("Second"), button("Done", "", 100), at("text", fmt.Sprint(tick), "", 200))...)...)
			}
		}
		return nil
	}
	started := time.Now()
	response := (&Executor{Backend: s}).Execute(t.Context(), steps(tap("Next"), tap("Done")))
	mustWork(t, response)
	mustLog(t, s, "tap Next", "tap Done")
	if second := response.Flow.Steps[1].Milliseconds; second > 600 || time.Since(started) < settleTimeout {
		t.Errorf("the second step took %d ms", second)
	}
}

func TestATargetThatMoves(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("Next", "", 700)), lag: 40 * time.Millisecond}
	s.do = func(s *flowApp, _ Command, hit string) error {
		if hit != "Next" {
			return nil
		}
		for frame := range 15 {
			// Another button follows Pay down the screen, so a tap at an old place would hit it.
			y := 40 * frame
			s.later(time.Duration(frame)*30*time.Millisecond, place(append(filler("Sheet"), button("Cancel", "", y), button("Pay", "", y+40))...)...)
		}
		return nil
	}
	mustWork(t, play(t, s, tap("Next"), tap("Pay")))
	mustLog(t, s, "tap Next", "tap Pay")
}

func TestACoveredTargetIsTappedOnceItIsFree(t *testing.T) {
	t.Parallel()
	cover := Element{Role: "button", Label: "Toast", X: 0, Y: 50, Width: 300, Height: 200, Blocks: true}
	s := &flowApp{screen: place(button("Save", "", 100), cover)}
	s.later(600*time.Millisecond, place(button("Save", "", 100))...)
	mustWork(t, play(t, s, tap("Save")))
	mustLog(t, s, "tap Save")

	t.Run("never free", func(t *testing.T) {
		t.Parallel()
		s := &flowApp{screen: place(button("Save", "", 100), cover)}
		mustFail(t, play(t, s, tap("Save")), "not_sent", `"Save" is under button "Toast"`)
		mustLog(t, s)
	})
}

// A keyboard's suggestion can have the same label as a control. The flow says so and not just that it failed.
func TestALabelThatIsAKeyToo(t *testing.T) {
	t.Parallel()
	reads := 0
	backend := keyedBackend{reads: &reads, keyboard: Keyboard{Editable: true, Letters: true, Keys: []Element{{Role: "key", Label: "Krrish", X: 0, Y: 1250, Width: 100, Height: 50, Blocks: true}}}}
	backend.funcBackend = func(command Command) (Result, error) {
		if command.Op != "snapshot" {
			t.Errorf("sent %s", command.Op)
		}
		return Result{FrameUnit: "px", Elements: []Element{
			{Role: "checkbox", Label: "Krrish", Y: 100, Width: 100, Height: 100, Order: 1, End: 1, Blocks: true},
			{Role: keyboardRole, Y: 1200, Width: 1000, Height: 800, Order: 90, End: 90},
		}}, nil
	}
	mustFail(t, (&Executor{Backend: backend}).Execute(t.Context(), steps(tap("Krrish"))), "not_sent", "close the keyboard first with hide-keyboard")
	mustFail(t, (&Executor{Backend: backend}).Execute(t.Context(), steps(tap("Rudy"))), "not_sent", `"Rudy" is not on the screen`)
}

func TestTwoMatches(t *testing.T) {
	t.Parallel()
	two := place(button("Edit", "one", 100), button("Edit", "two", 200))
	s := &flowApp{screen: two}
	s.later(500*time.Millisecond, place(button("Edit", "two", 200))...)
	mustWork(t, play(t, s, tap("Edit")))
	mustLog(t, s, "tap two")

	t.Run("for good", func(t *testing.T) {
		t.Parallel()
		s := &flowApp{screen: two}
		response := play(t, s, tap("Edit"), tap("Other"))
		mustFail(t, response, "not_sent", `"Edit" is the label of 2 controls`)
		mustLog(t, s)
		if len(response.Flow.Steps) != 1 || !response.Flow.Steps[0].Failed || len(response.Elements) != 2 {
			t.Errorf("%+v", response)
		}
	})
}

func TestADialogStopsAFlowUnlessAStepNamesItsButton(t *testing.T) {
	t.Parallel()
	app := place(button("Scan", "", 100), button("Continue", "app", 200))
	dialog := place(Element{Role: systemDialogRole, Label: "Allow camera?", Width: 300, Height: 300}, button("Don't Allow", "", 100), button("Allow", "", 200))
	scan := func(s *flowApp, _ Command, hit string) error {
		switch hit {
		case "Scan":
			s.later(100*time.Millisecond, dialog...)
		case "Allow", "Don't Allow":
			s.later(50*time.Millisecond, app...)
		}
		return nil
	}
	s := &flowApp{screen: app, do: scan}
	response := play(t, s, tap("Scan"), tap("Continue"))
	mustFail(t, response, "not_sent", "a system dialog is in front")
	mustLog(t, s, "tap Scan")
	if !showsDialog(response.Result) {
		t.Error("the dialog isn't in the answer")
	}

	s = &flowApp{screen: app, do: scan}
	mustFail(t, play(t, s, tap("Scan"), Request{Op: "back"}), "not_sent", "a system dialog is in front")
	mustLog(t, s, "tap Scan")

	s = &flowApp{screen: app, do: scan}
	mustWork(t, play(t, s, tap("Scan"), tap("Allow"), tap("Continue")))
	mustLog(t, s, "tap Scan", "tap Allow", "tap app")
}

func TestAnUnknownOutcomeStopsTheFlow(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("Pay", "", 100), button("Next", "", 200))}
	s.do = func(*flowApp, Command, string) error { return errors.New("no answer") }
	response := play(t, s, tap("Pay"), tap("Next"))
	mustFail(t, response, "outcome_unknown", "may or may not")
	mustLog(t, s, "tap Pay")
	if len(response.Elements) != 2 {
		t.Error("the screen is missing")
	}
}

func TestAFlowStopsBetweenSteps(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	s := &flowApp{screen: place(button("One", "", 100), button("Two", "", 200))}
	finished := false
	s.do = func(*flowApp, Command, string) error {
		cancel()
		time.Sleep(50 * time.Millisecond)
		finished = true
		return nil
	}
	response := (&Executor{Backend: s}).Execute(ctx, steps(tap("One"), tap("Two")))
	mustFail(t, response, "cancelled", "nothing was sent for this step")
	mustLog(t, s, "tap One")
	if !finished || len(response.Flow.Steps) != 2 || response.Flow.Steps[0].Failed {
		t.Errorf("%+v", response.Flow)
	}
}

func TestAStopWhileAStepLooksForItsTarget(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	s := &flowApp{screen: place(button("One", "", 100))}
	started := time.Now()
	mustFail(t, (&Executor{Backend: s}).Execute(ctx, steps(tap("Two"))), "cancelled", "")
	if time.Since(started) > time.Second {
		t.Error("it went on looking")
	}
	mustLog(t, s)
}

func TestWaitDoesNotPassOnTheOldScreen(t *testing.T) {
	t.Parallel()
	old := place(append(filler("Expense"), at("text", "₹570", "", 50), button("Save", "", 100))...)
	s := &flowApp{screen: old, do: func(s *flowApp, _ Command, _ string) error {
		s.later(500*time.Millisecond, place(append(filler("Expense"), at("text", "₹600", "", 50), button("Save", "", 100))...)...)
		return nil
	}}
	mustFail(t, play(t, s, tap("Save"), Request{Op: "wait", Label: "₹570", Timeout: 2 * time.Second}), "wait_timeout", "₹570")

	// Not certain while the app hasn't reacted.
	s = &flowApp{screen: old}
	mustFail(t, play(t, s, tap("Save"), Request{Op: "wait", Label: "₹570", Timeout: 2 * time.Second}), "wait_timeout", "before the last action too")

	// Still true once settled.
	s = &flowApp{screen: old}
	started := time.Now()
	mustWork(t, play(t, s, tap("Save"), Request{Op: "wait", Label: "₹570", Timeout: DefaultWait}))
	if time.Since(started) < settleTimeout {
		t.Error("the old screen was taken at once")
	}

	// Gone before the action, and there again after it.
	s = &flowApp{screen: old, do: func(s *flowApp, _ Command, _ string) error {
		s.later(500*time.Millisecond, place(append(filler("Expense"), at("text", "Error", "", 50))...)...)
		return nil
	}}
	mustFail(t, play(t, s, tap("Save"), Request{Op: "wait", Label: "Error", Gone: true, Timeout: 2 * time.Second}), "wait_timeout", "still on screen")
}

func TestExpectInAFlow(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("Save", "", 100)), do: func(s *flowApp, _ Command, _ string) error {
		s.later(100*time.Millisecond, place(at("text", "Saved", "", 100))...)
		return nil
	}}
	mustWork(t, play(t, s, Request{Op: "tap", Label: "Save", Expect: "Saved"}))
	s = &flowApp{screen: place(button("Save", "", 100), at("text", "Saved", "", 200))}
	mustFail(t, play(t, s, Request{Op: "tap", Label: "Save", Expect: "Saved"}), "expect_already_visible", "")
	mustLog(t, s)
}

func TestTypeAndTapsInAFlow(t *testing.T) {
	t.Parallel()
	field := at("text-field", "Name", "", 100)
	s := &flowApp{screen: place(at("text", "Name", "", 50), field, button("4", "", 200), button("5", "", 250), button("e", "", 300))}
	var typed string
	s.do = func(s *flowApp, command Command, _ string) error {
		typed += command.Text
		return nil
	}
	mustWork(t, play(t, s, Request{Op: "type", Label: "Name", Text: "Dinner"}, Request{Op: "taps", Targets: []string{"4", "5:x2"}, Gap: DefaultGap}))
	mustLog(t, s, "fill Name", "taps 4 5 5")
	if typed != "Dinner" {
		t.Error(typed)
	}
	s.do = func(*flowApp, Command, string) error { return fmt.Errorf("%w: it is covered", ErrNotSent) }
	if response := play(t, s, Request{Op: "type", Label: "Name", Text: "hunter2"}); response.Failure == nil || strings.Contains(response.Failure.Message, "hunter2") {
		t.Errorf("%+v", response.Failure)
	}
}

func TestAFlowNeverUsesARef(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("One", "", 100))}
	executor := &Executor{Backend: s}
	printed := executor.Execute(t.Context(), Request{Op: "see"})
	flow := steps(tap(printed.Elements[0].Ref))
	if flow.Validate() == nil {
		t.Error("a ref was accepted")
	}
	if _, refusal, ok := (&tapFinder{Executor: &Executor{Backend: s, screen: executor.screen, published: executor.published, inFlow: true}, ctx: t.Context()}).find(printed.Elements[0].Ref); ok || refusal.Failure == nil {
		t.Error("a ref was found")
	}
}

func TestAFailedShotFailsTheFlow(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("One", "", 100)), do: func(*flowApp, Command, string) error { return errors.New("disk full") }}
	mustFail(t, play(t, s, Request{Op: "shot", Path: "/x.png"}, tap("One")), "read_failed", "disk full")
	mustLog(t, s, "screenshot")
	mustFail(t, play(t, s, Request{Op: "set", Setting: Appearance, Value: "dark"}), "outcome_unknown", "disk full")
}

func TestStepsAreReportedOneByOne(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(button("One", "", 100))}
	executor := &Executor{Backend: s, Observe: true}
	var done []StepDone
	executor.OnStep = func(step StepDone) { done = append(done, step) }
	response := executor.Execute(t.Context(), steps(tap("One"), tap("Missing one")))
	mustFail(t, response, "not_sent", `"Missing one" did not appear`)
	if len(done) != 2 || done[0].Request.Ref == "" || done[0].Request.Label != "" || !done[0].Observed.Sent || done[1].Request.Label != "" || done[1].Observed.Sent {
		t.Errorf("%+v", done)
	}
}

// watchedApp says when its screen changes, and its quick reads can catch a window on its way in.
type watchedApp struct{ *flowApp }

func (watchedApp) WaitChange(_ context.Context, limit time.Duration) {
	time.Sleep(min(limit, 10*time.Millisecond))
}

func TestAnActionNeverFollowsAQuickRead(t *testing.T) {
	t.Parallel()
	app := &flowApp{screen: place(append(filler("First"), button("Next", "", 100))...)}
	app.do = func(s *flowApp, command Command, hit string) error {
		if s.quick {
			t.Errorf("%s %s followed a quick read", command.Op, hit)
		}
		if hit == "Next" {
			s.later(100*time.Millisecond, place(append(filler("Second"), button("Next", "second", 100), button("Done", "", 200))...)...)
		}
		return nil
	}
	mustWork(t, (&Executor{Backend: watchedApp{app}}).Execute(t.Context(), steps(tap("Next"), tap("Done"), tap("Next"))))
	mustLog(t, app, "tap Next", "tap Done", "tap second")
}

func TestAKeyboardKeyInAFlow(t *testing.T) {
	t.Parallel()
	reads := 0
	var sent []Command
	backend := keyedBackend{reads: &reads, keyboard: Keyboard{Editable: true, Letters: true, Keys: []Element{{Role: "key", Label: "Search", X: 900, Y: 1700, Width: 100, Height: 100, Blocks: true}}}}
	backend.funcBackend = func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return Result{FrameUnit: "px", Elements: []Element{
				{Role: "button", Label: "Go", Width: 100, Height: 100, Order: 1, End: 1, Blocks: true},
				{Role: keyboardRole, Y: 1200, Width: 1000, Height: 800, Order: 90, End: 90},
			}}, nil
		}
		sent = append(sent, command)
		return Result{}, nil
	}
	executor := &Executor{Backend: backend, Observe: true}
	var done []StepDone
	executor.OnStep = func(step StepDone) { done = append(done, step) }
	mustWork(t, executor.Execute(t.Context(), steps(tap("Search"))))
	if len(sent) != 1 || sent[0].Op != "taps" || len(sent[0].Taps) != 1 || !sent[0].Taps[0].Key {
		t.Errorf("sent %+v", sent)
	}
	// The trail knows a key by this, and leaves it out.
	if len(done) != 1 || done[0].Request.Op != "taps" || len(done[0].Observed.Taps) != 1 || !done[0].Observed.Taps[0].Key {
		t.Errorf("%+v", done)
	}
}

// A save that takes 3 s leaves the form as it is until then, with the same text and button as the next screen.
func TestASlowSaveWithTheSameTextOnBothScreens(t *testing.T) {
	t.Parallel()
	total := at("text", "₹570", "", 50)
	form := place(append(filler("Form"), total, button("Save", "form", 100))...)
	saved := place(append(filler("Expense"), total, button("Save", "saved", 100))...)
	app := func() *flowApp {
		return &flowApp{screen: form, do: func(s *flowApp, _ Command, hit string) error {
			if hit == "form" {
				s.later(3*time.Second, saved...)
			}
			return nil
		}}
	}
	s := app()
	response := play(t, s, tap("Save"), Request{Op: "wait", Label: "₹570", Timeout: DefaultWait})
	mustWork(t, response)
	if took := response.Flow.Steps[1].Milliseconds; took < 2900 {
		t.Errorf("the wait passed on the form, after %d ms", took)
	}
	s = app()
	mustWork(t, play(t, s, tap("Save"), tap("Save")))
	mustLog(t, s, "tap form", "tap saved")
}

func TestAnInertActionNeedsNoReaction(t *testing.T) {
	t.Parallel()
	pending := &lastAction{before: Result{Elements: place(button("One", "", 100))}, known: true, at: time.Now().Add(-2 * unchangedWait)}
	f := &flowRun{pending: pending}
	if f.isResult(pending.before, true, unchangedWait, time.Now(), false) {
		t.Error("a screen without a reaction was taken for the result")
	}
	pending.inert = true
	if !f.isResult(pending.before, true, unchangedWait, time.Now(), false) {
		t.Error("nothing could react, and still it was waited for")
	}
}
