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
