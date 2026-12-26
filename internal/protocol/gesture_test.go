package protocol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestHoldAndSwipeGoToTheRef(t *testing.T) {
	backend := &screenBackend{screen: []Element{{Role: "button", Label: "Row", X: 100, Y: 200, Width: 200, Height: 40}}}
	executor := &Executor{Backend: backend}
	for _, test := range []struct {
		request Request
		want    Command
	}{
		{Request{Op: "hold"}, Command{Op: "hold", X: 200, Y: 220}},
		{Request{Op: "swipe", Direction: "left"}, Command{Op: "swipe", Direction: "left", X: 270, Y: 220, X2: 130, Y2: 220}},
		{Request{Op: "swipe", Direction: "right"}, Command{Op: "swipe", Direction: "right", X: 130, Y: 220, X2: 270, Y2: 220}},
	} {
		printed := executor.Execute(context.Background(), Request{Op: "see"})
		request := test.request
		request.Ref = printed.Elements[0].Ref
		backend.sent = nil
		if response := executor.Execute(context.Background(), request); response.Failure != nil {
			t.Fatal(response.Failure)
		}
		if len(backend.sent) != 1 || !reflect.DeepEqual(backend.sent[0], test.want) {
			t.Fatalf("%s sent %+v, want %+v", request.Op, backend.sent, test.want)
		}
	}
}

func TestSwipeWithoutARefLeavesThePointsToTheBackend(t *testing.T) {
	backend := &screenBackend{screen: []Element{{Role: "button", Label: "Row", X: 100, Y: 200, Width: 200, Height: 40}}}
	executor := &Executor{Backend: backend}
	executor.Execute(context.Background(), Request{Op: "swipe", Direction: "left"})
	if len(backend.sent) != 1 || !reflect.DeepEqual(backend.sent[0], Command{Op: "swipe", Direction: "left"}) {
		t.Fatalf("sent %+v", backend.sent)
	}
}

func TestGesturesOnACoveredRefSendNothing(t *testing.T) {
	for _, request := range []Request{{Op: "hold"}, {Op: "swipe", Direction: "left"}, {Op: "swipe", Direction: "down"}} {
		backend := &screenBackend{screen: []Element{
			{Role: "button", Label: "Row", X: 100, Y: 200, Width: 200, Height: 40, Order: 1, End: 1, Blocks: true},
			{Role: "button", Label: "Sheet", X: 0, Y: 100, Width: 500, Height: 400, Order: 2, End: 2, Blocks: true},
		}}
		executor := &Executor{Backend: backend}
		printed := executor.Execute(context.Background(), Request{Op: "see"})
		request.Ref = printed.Elements[0].Ref
		response := executor.Execute(context.Background(), request)
		if response.Failure == nil || response.Failure.Code != "not_sent" || len(backend.sent) != 0 {
			t.Fatalf("%s: response %+v, sent %+v", request.Op, response.Failure, backend.sent)
		}
	}
}

// windowBackend shows one screen per window, and a gesture moves it to the next app and window.
type windowBackend struct {
	app, window  string
	nextApp      string
	nextWindow   string
	label, after string
}

func (b *windowBackend) Call(_ context.Context, command Command) (Result, error) {
	switch command.Op {
	case "swipe", "scroll":
		b.app, b.window, b.label = b.nextApp, b.nextWindow, b.after
	case "snapshot":
		return Result{App: b.app, Window: b.window, Elements: []Element{{Role: "text", Label: b.label, X: 10, Y: 10, Width: 100, Height: 40}}}, nil
	}
	return Result{}, nil
}

func (b *windowBackend) Close() error { return nil }

func TestAGestureThatOpensAScreenSaysSo(t *testing.T) {
	tests := []struct {
		name            string
		request         Request
		nextApp, window string
		want            string
	}{
		{"swipe opens a row", Request{Op: "swipe", Direction: "left"}, "com.example", "2",
			"This swipe opened a new screen. A list that doesn't scroll sideways treats a swipe as a tap."},
		{"scroll opens a row", Request{Op: "scroll", Direction: "down"}, "com.example", "2",
			"This scroll opened a new screen. A view that doesn't scroll treats a scroll as a tap."},
		{"swipe down closes a sheet", Request{Op: "swipe", Direction: "down"}, "com.example", "2",
			"This swipe opened a new screen or closed one. A view that doesn't scroll treats a swipe as a tap."},
		{"same window", Request{Op: "swipe", Direction: "left"}, "com.example", "1", ""},
		{"another app", Request{Op: "swipe", Direction: "right"}, "com.example.feed", "2", ""},
		{"no window known", Request{Op: "swipe", Direction: "left"}, "", "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := &windowBackend{app: "com.example", window: "1", nextApp: test.nextApp, nextWindow: test.window, label: "Settings", after: "Apps"}
			if test.window == "" {
				backend.app, backend.window = "", ""
			}
			executor := &Executor{Backend: backend}
			executor.Execute(context.Background(), Request{Op: "see"})
			response := executor.Execute(context.Background(), test.request)
			if response.Failure != nil {
				t.Fatal(response.Failure)
			}
			if response.Note != test.want {
				t.Fatalf("note %q, want %q", response.Note, test.want)
			}
		})
	}
}

func TestVerticalSwipesOnARef(t *testing.T) {
	const height = 1000
	row := Element{Role: "button", Label: "Row", X: 100, Y: 480, Width: 200, Height: 40, Order: 1, End: 1, Blocks: true}
	at := func(y, size int) Element {
		element := row
		element.Y, element.Height = y, size
		return element
	}
	for _, test := range []struct {
		name      string
		target    Element
		cover     *Element
		direction string
		// from and to are the ends of the swipe, or both 0 when it is refused.
		from, to int
	}{
		{"down from the middle", row, nil, "down", 500, 920},
		{"up from the middle", row, nil, "up", 500, 80},
		{"down stops after half the screen", at(180, 40), nil, "down", 200, 700},
		{"down from a whole list", at(0, 1000), nil, "down", 500, 920},
		{"down from a low, tall list starts higher for room", at(500, 500), nil, "down", 600, 920},
		{"up from a high, tall list starts lower for room", at(0, 500), nil, "up", 400, 80},
		{"down at the bottom has no room", at(900, 40), nil, "down", 0, 0},
		{"up at the top has no room", at(100, 40), nil, "up", 0, 0},
		{"down from the edge that opens notifications", at(0, 40), nil, "down", 0, 0},
		{"up from the edge that goes home", at(960, 40), nil, "up", 0, 0},
		{"around a cover", at(200, 400), &Element{Role: "button", Label: "Play", X: 0, Y: 380, Width: 500, Height: 60, Order: 2, End: 2, Blocks: true}, "down", 280, 780},
	} {
		t.Run(test.name, func(t *testing.T) {
			elements := []Element{test.target}
			if test.cover != nil {
				elements = append(elements, *test.cover)
			}
			var sent []Command
			executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
				if command.Op == "snapshot" {
					return Result{Elements: elements, Height: height}, nil
				}
				sent = append(sent, command)
				return Result{Inert: true}, nil
			})}
			printed := executor.Execute(context.Background(), Request{Op: "see"})
			response := executor.Execute(context.Background(), Request{Op: "swipe", Direction: test.direction, Ref: printed.Elements[0].Ref})
			if test.from == 0 {
				if response.Failure == nil || response.Failure.Code != "not_sent" || !strings.Contains(response.Failure.Message, "too close to the edge") || len(sent) != 0 {
					t.Fatalf("response %+v, sent %+v", response.Failure, sent)
				}
				return
			}
			if response.Failure != nil {
				t.Fatal(response.Failure)
			}
			if len(sent) != 1 || sent[0].Y != test.from || sent[0].Y2 != test.to || sent[0].X != sent[0].X2 || sent[0].X < 100 || sent[0].X >= 300 {
				t.Fatalf("sent %+v, want one swipe from %d to %d", sent, test.from, test.to)
			}
		})
	}
}

func TestAFailedVerticalSwipeIsNotRepeated(t *testing.T) {
	sent := 0
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return Result{Elements: []Element{{Role: "button", Label: "Row", X: 1, Y: 1, Width: 10, Height: 10}}}, nil
		}
		sent++
		return Result{}, errors.New("connection lost")
	})}
	response := executor.Execute(context.Background(), Request{Op: "swipe", Direction: "down"})
	if response.Failure == nil || response.Failure.Code != "outcome_unknown" || sent != 1 {
		t.Fatalf("response %+v after %d swipes", response.Failure, sent)
	}
}

func TestRowsKeepTheirRefsAfterASwipeUp(t *testing.T) {
	moved := 0
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op != "snapshot" {
			moved = 100
			return Result{Inert: true}, nil
		}
		var rows []Element
		for index, label := range []string{"One", "Two", "Three"} {
			rows = append(rows, Element{Role: "button", Label: label, X: 0, Y: 300 + index*50 - moved, Width: 200, Height: 40})
		}
		return Result{Elements: rows}, nil
	})}
	before := executor.Execute(context.Background(), Request{Op: "see"})
	after := executor.Execute(context.Background(), Request{Op: "swipe", Direction: "up"})
	if after.Changes == nil || !after.Changes.Moved || after.Elements[0].Ref != before.Elements[0].Ref {
		t.Fatalf("rows that moved with the finger got new refs: %+v", after.Result)
	}
}

func TestStopOutcomes(t *testing.T) {
	for _, test := range []struct {
		name      string
		err       error
		code      string
		keepsRefs bool
	}{
		{"stopped", nil, "", false},
		{"no such app", fmt.Errorf("%w: not installed", ErrNotSent), "not_sent", true},
		{"cut off", context.DeadlineExceeded, "outcome_unknown", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sent []string
			executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
				if command.Op == "snapshot" {
					return Result{Elements: []Element{{Role: "button", Label: "Save", X: 1, Y: 1, Width: 10, Height: 10}}}, nil
				}
				sent = append(sent, command.Op)
				return Result{Text: "Stopped com.example.app"}, test.err
			})}
			ref := executor.Execute(context.Background(), Request{Op: "see"}).Elements[0].Ref
			response := executor.Execute(context.Background(), Request{Op: "stop"})
			code := ""
			if response.Failure != nil {
				code = response.Failure.Code
			} else if response.Text != "Stopped com.example.app" {
				t.Fatalf("result %+v", response.Result)
			}
			if code != test.code || len(sent) != 1 {
				t.Fatalf("code %q, sent %v", code, sent)
			}
			if test.keepsRefs {
				return
			}
			for _, op := range []string{"tap", "hold", "type"} {
				if response := executor.Execute(context.Background(), Request{Op: op, Ref: ref}); response.Failure == nil || response.Failure.Code != "stale_ref" {
					t.Fatalf("%s with an old ref: %+v", op, response.Failure)
				}
			}
			if len(sent) != 1 {
				t.Fatalf("an old ref sent %v", sent[1:])
			}
		})
	}
}
