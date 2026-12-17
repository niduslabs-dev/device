package protocol

import (
	"context"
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
		if len(backend.sent) != 1 || backend.sent[0] != test.want {
			t.Fatalf("%s sent %+v, want %+v", request.Op, backend.sent, test.want)
		}
	}
}

func TestSwipeWithoutARefLeavesThePointsToTheBackend(t *testing.T) {
	backend := &screenBackend{screen: []Element{{Role: "button", Label: "Row", X: 100, Y: 200, Width: 200, Height: 40}}}
	executor := &Executor{Backend: backend}
	executor.Execute(context.Background(), Request{Op: "swipe", Direction: "left"})
	if len(backend.sent) != 1 || backend.sent[0] != (Command{Op: "swipe", Direction: "left"}) {
		t.Fatalf("sent %+v", backend.sent)
	}
}

func TestGesturesOnACoveredRefSendNothing(t *testing.T) {
	for _, request := range []Request{{Op: "hold"}, {Op: "swipe", Direction: "left"}} {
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
