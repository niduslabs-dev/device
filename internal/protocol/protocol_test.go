package protocol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeBackend struct {
	call func(context.Context, Command) (Result, error)
}

func (b fakeBackend) Call(ctx context.Context, command Command) (Result, error) {
	return b.call(ctx, command)
}

func (b fakeBackend) Close() error { return nil }

func fakeScreen(label string) Result {
	return Result{FrameUnit: "px", Elements: []Element{
		{Label: label, X: 10, Y: 20, Width: 20, Height: 20},
	}}
}

func see(t *testing.T, e *Executor) []Element {
	t.Helper()
	response := e.Execute(context.Background(), Request{Op: "see"})
	if response.Failure != nil {
		t.Fatal(response.Failure)
	}
	return response.Elements
}

func TestARefThatIsNoLongerPrintedSendsNothing(t *testing.T) {
	actions, label := 0, "Open"
	e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		if command.Op != "snapshot" {
			actions++
		}
		return fakeScreen(label), nil
	}}}
	first := see(t, e)
	if again := see(t, e); first[0].Ref != "e1" || again[0].Ref != "e1" {
		t.Fatalf("an unchanged element changed its ref: %v, %v", first, again)
	}
	label = "Close"
	if other := see(t, e); other[0].Ref != "e2" {
		t.Fatalf("another element got %v", other)
	}
	for _, request := range []Request{{Op: "tap", Ref: "e1"}, {Op: "type", Ref: "e1", Text: "x"}, {Op: "tap", Ref: "e99"}} {
		response := e.Execute(context.Background(), request)
		if response.Failure == nil || response.Failure.Code != "stale_ref" || actions != 0 {
			t.Fatalf("stale %s reached the backend: %+v", request.Op, response)
		}
	}
}

func TestVerifiedTap(t *testing.T) {
	var operations []string
	e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		operations = append(operations, command.Op)
		if command.Op == "tap" {
			if command.X != 20 || command.Y != 30 {
				t.Fatalf("unexpected tap: %+v", command)
			}
			return Result{}, nil
		}
		if len(operations) < 3 {
			return fakeScreen("Open"), nil
		}
		return fakeScreen("Details"), nil
	}}}
	ref := see(t, e)[0].Ref
	response := e.Execute(context.Background(), Request{Op: "tap", Ref: ref, Expect: "Open"})
	if response.Failure == nil || response.Failure.Code != "expect_already_visible" || len(operations) != 1 {
		t.Fatalf("expected label was already visible: %+v, %v", response, operations)
	}
	response = e.Execute(context.Background(), Request{Op: "tap", Ref: ref, Expect: "Details"})
	if response.Failure != nil || response.Elements[0].Label != "Details" || response.Elements[0].Ref == ref {
		t.Fatalf("unexpected tap result: %+v, %v", response, operations)
	}
}

func TestMutationsDispatchOnce(t *testing.T) {
	for _, test := range []struct {
		name      string
		request   Request
		err       error
		code      string
		keepsRefs bool
	}{
		{name: "tap lost", request: Request{Op: "tap"}, err: errors.New("lost response"), code: "outcome_unknown"},
		{name: "type lost", request: Request{Op: "type", Text: "secret"}, err: errors.New("lost response"), code: "outcome_unknown"},
		{name: "type into a field that was replaced", request: Request{Op: "type", Text: "secret"}, err: fmt.Errorf("%w: the field went away", ErrNotTyped), code: "not_typed"},
		{name: "scroll lost", request: Request{Op: "scroll", Direction: "down"}, err: errors.New("lost response"), code: "outcome_unknown"},
		{name: "back withheld", request: Request{Op: "back"}, err: fmt.Errorf("%w: no Back button", ErrNotSent), code: "not_sent", keepsRefs: true},
		{name: "type unsupported", request: Request{Op: "type"}, err: ErrUnsupported, code: "unsupported", keepsRefs: true},
		{name: "backend stopped", request: Request{Op: "open", App: "a"}, err: ErrBackendStopped, code: "backend_stopped"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
				if command.Op == "snapshot" {
					return fakeScreen("Open"), nil
				}
				calls++
				return Result{}, test.err
			}}}
			ref := e.publish(fakeScreen("Open"), printed{}, "").Elements[0].Ref
			request := test.request
			if request.Op == "tap" || request.Op == "type" {
				request.Ref = ref
			}
			response := e.Execute(context.Background(), request)
			if calls != 1 || response.Failure == nil || response.Failure.Code != test.code {
				t.Fatalf("got %d calls and %+v", calls, response.Failure)
			}
			if strings.Contains(response.Failure.Message, "secret") {
				t.Fatal("failure repeats typed text")
			}
			if _, ok := e.resolve(ref); ok != test.keepsRefs {
				t.Fatalf("ref valid after %s: %v", test.name, ok)
			}
		})
	}
}

func TestMissingLabelReturnsTheScreen(t *testing.T) {
	taps := 0
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		if command.Op == "tap" {
			taps++
			return Result{}, nil
		}
		return fakeScreen("Loading"), nil
	}}}
	ref := e.publish(fakeScreen("Open"), printed{}, "").Elements[0].Ref
	response := e.Execute(ctx, Request{Op: "tap", Ref: ref, Expect: "Details"})
	if taps != 1 || response.Failure == nil || response.Failure.Code != "expect_not_seen" {
		t.Fatalf("got %d taps and %+v", taps, response.Failure)
	}
	if len(response.Elements) != 1 || response.Elements[0].Label != "Loading" || response.Elements[0].Ref == "" {
		t.Fatalf("screen after a missed label: %+v", response.Elements)
	}
}

func TestSettleWaitsForTheChangeToStop(t *testing.T) {
	start := time.Now()
	reads := 0
	e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		if command.Op != "snapshot" {
			return Result{}, nil
		}
		reads++
		switch elapsed := time.Since(start); {
		case elapsed < 500*time.Millisecond:
			return fakeScreen("Open"), nil
		case elapsed < 600*time.Millisecond:
			return fakeScreen("Half"), nil
		}
		return fakeScreen("Done"), nil
	}}}
	e.publish(fakeScreen("Open"), printed{}, "")
	response := e.Execute(context.Background(), Request{Op: "back"})
	if response.Failure != nil || response.Elements[0].Label != "Done" {
		t.Fatalf("got %+v after %d reads and %s", response, reads, time.Since(start))
	}
}

func TestOnlyAnInertActionSettlesEarlyOnTheOldScreen(t *testing.T) {
	for _, inert := range []bool{true, false} {
		start := time.Now()
		e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
			if command.Op != "snapshot" {
				return Result{Inert: inert}, nil
			}
			if time.Since(start) < 700*time.Millisecond {
				return fakeScreen("Open"), nil
			}
			return fakeScreen("Late"), nil
		}}}
		ref := e.publish(fakeScreen("Open"), printed{}, "").Elements[0].Ref
		response := e.Execute(context.Background(), Request{Op: "tap", Ref: ref})
		want := "Late"
		if inert {
			want = "Open"
		}
		if response.Failure != nil || response.Elements[0].Label != want {
			t.Fatalf("inert %v: got %+v after %s", inert, response, time.Since(start))
		}
		if inert && time.Since(start) >= 700*time.Millisecond {
			t.Fatalf("an inert tap took %s to settle", time.Since(start))
		}
	}
}

type watchingBackend struct{ fakeBackend }

func (watchingBackend) WaitChange(ctx context.Context, limit time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(limit):
	}
}

func TestExpectWaitsForAMovingLabelToHoldStill(t *testing.T) {
	reads := 0
	e := &Executor{Backend: watchingBackend{fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		if command.Op != "snapshot" {
			return Result{}, nil
		}
		reads++
		screen := fakeScreen("Details")
		screen.Elements[0].X = min(reads, 4) * 10
		return screen, nil
	}}}}
	ref := e.publish(fakeScreen("Open"), printed{}, "").Elements[0].Ref
	response := e.Execute(context.Background(), Request{Op: "tap", Ref: ref, Expect: "Details"})
	if response.Failure != nil || response.Elements[0].X != 40 {
		t.Fatalf("got %+v after %d reads", response, reads)
	}
}

func TestSettleAcceptsAnUnchangedScreenLate(t *testing.T) {
	e := &Executor{Backend: fakeBackend{call: func(context.Context, Command) (Result, error) {
		return fakeScreen("Open"), nil
	}}}
	e.publish(fakeScreen("Open"), printed{}, "")
	start := time.Now()
	response := e.Execute(context.Background(), Request{Op: "scroll", Direction: "up"})
	if response.Failure != nil || time.Since(start) < unchangedWait {
		t.Fatalf("got %+v after %s", response, time.Since(start))
	}
}

func TestCompact(t *testing.T) {
	got := compact([]Element{
		{Role: "window", Label: "App", Width: 400, Height: 800},
		{Role: "cell", Label: "General", Y: 100, Width: 400, Height: 50},
		{Role: "text", Label: "General", X: 20, Y: 110, Width: 80, Height: 20},
		{Role: "other", ID: "container", Width: 400, Height: 800},
		{Role: "other", Label: "Vertical scroll bar, 2 pages", Width: 10, Height: 800},
		{Role: "switch", ID: "wifi", Y: 200, Width: 50, Height: 30},
		{Role: "android.widget.TextView", Label: "Network\n& internet", Y: 300, Width: 100, Height: 30},
		{Role: "button", Label: "Offscreen"},
	})
	want := []string{"cell|General", "switch|", "text|Network & internet"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for index, element := range got {
		if element.Role+"|"+element.Label != want[index] {
			t.Fatalf("element %d: got %+v, want %s", index, element, want[index])
		}
	}
}

func TestDecodeRequest(t *testing.T) {
	for input, valid := range map[string]bool{
		`{"op":"see"}`:                          true,
		`{"op":"tap","ref":"e1","expect":"Hi"}`: true,
		`{"op":"tap"}`:                          false,
		`{"op":"scroll","direction":"left"}`:    false,
		`{"op":"back","expect":"Hi"}`:           false,
		`{"op":"see"} {}`:                       false,
		`{"op":"release"}`:                      false,
	} {
		if _, err := DecodeRequest(strings.NewReader(input)); (err == nil) != valid {
			t.Errorf("%s: %v", input, err)
		}
	}
}

// animatingBackend answers like a backend whose app is halfway through a push: the new label is
// readable at once, and the screen is only whole in a read that waited for the animation.
type animatingBackend struct{ acted bool }

func (b *animatingBackend) Call(_ context.Context, command Command) (Result, error) {
	element := func(role, label string, y int) Element {
		return Element{Role: role, Label: label, Y: y, Width: 100, Height: 40}
	}
	switch {
	case command.Op != "snapshot":
		b.acted = true
		return Result{}, nil
	case !b.acted:
		return Result{Elements: []Element{element("button", "General", 100)}}, nil
	case !command.Idle:
		return Result{Elements: []Element{element("button", "General", 100), element("button", "About", 200)}}, nil
	}
	return Result{Elements: []Element{element("button", "Back", 0), element("button", "About", 200)}}, nil
}

func (b *animatingBackend) Close() error { return nil }

func TestReadsAfterAnActionWaitForAnimations(t *testing.T) {
	for name, expect := range map[string]string{"verified tap": "About", "settled tap": ""} {
		t.Run(name, func(t *testing.T) {
			backend := &animatingBackend{}
			executor := &Executor{Backend: backend}
			before := executor.Execute(context.Background(), Request{Op: "see"})
			response := executor.Execute(context.Background(), Request{Op: "tap", Ref: before.Elements[0].Ref, Expect: expect})
			if response.Failure != nil {
				t.Fatal(response.Failure.Message)
			}
			var labels []string
			for _, element := range response.Elements {
				labels = append(labels, element.Label)
			}
			if !slices.Equal(labels, []string{"Back", "About"}) {
				t.Fatalf("published %q, want the screen after the animation", labels)
			}
		})
	}
}

func TestWait(t *testing.T) {
	reads := 0
	e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		if command.Op != "snapshot" {
			t.Fatalf("wait sent %s", command.Op)
		}
		if reads++; reads < 3 {
			return fakeScreen("Loading"), nil
		}
		return fakeScreen("Ready"), nil
	}}}
	response := e.Execute(context.Background(), Request{Op: "wait", Label: "Ready", Timeout: 5 * time.Second})
	if response.Failure != nil || len(response.Elements) != 1 || response.Elements[0].Label != "Ready" || response.Elements[0].Ref == "" {
		t.Fatalf("wait did not print the screen with the label: %+v", response)
	}
	response = e.Execute(context.Background(), Request{Op: "wait", Label: "Never", Timeout: 200 * time.Millisecond})
	if response.Failure == nil || response.Failure.Code != "wait_timeout" || len(response.Elements) != 1 || response.Elements[0].Label != "Ready" {
		t.Fatalf("a timed out wait must fail with the last screen: %+v", response)
	}
}

func TestScheme(t *testing.T) {
	for target, want := range map[string]string{
		"splito://friends?a=1": "splito", "HTTPS://example.com": "https", "mailto:a@b.c": "mailto", "exp+splito://x": "exp+splito",
		"com.apple.Preferences": "", "com.android.settings": "", "": "",
	} {
		if got, isURL := Scheme(target); got != want || isURL != (want != "") {
			t.Fatalf("%q: %q, %v", target, got, isURL)
		}
	}
}
