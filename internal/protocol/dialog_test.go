package protocol

import (
	"context"
	"testing"
	"time"
)

// slidingDialog is a system dialog whose button reaches its place some time after the first read.
type slidingDialog struct {
	arrives time.Duration
	first   time.Time
	taps    []Command
}

func (b *slidingDialog) Call(_ context.Context, command Command) (Result, error) {
	switch command.Op {
	case "snapshot":
		if b.first.IsZero() {
			b.first = time.Now()
		}
		y := 500
		if time.Since(b.first) >= b.arrives {
			y = 900
		}
		return Result{Elements: []Element{
			{Role: systemDialogRole, Label: "Allow photos?", X: 10, Y: y - 200, Width: 300, Height: 400},
			{Role: "button", Label: "Don't allow", X: 16, Y: y, Width: 280, Height: 100},
		}}, nil
	case "tap":
		b.taps = append(b.taps, command)
	}
	return Result{}, nil
}

func (b *slidingDialog) Close() error { return nil }

func TestASystemDialogIsPrintedOnceItHoldsStill(t *testing.T) {
	backend := &slidingDialog{arrives: 250 * time.Millisecond}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	if got := printed.Elements[1].Y; got != 900 {
		t.Fatalf("printed the button at %d, while the dialog was moving", got)
	}
}

func TestATapOnADialogButtonThatMovedGoesToWhereItIs(t *testing.T) {
	backend := &slidingDialog{arrives: time.Hour}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	backend.arrives = 0
	response := executor.Execute(context.Background(), Request{Op: "tap", Ref: printed.Elements[1].Ref})
	if response.Failure != nil || len(backend.taps) != 1 || backend.taps[0].Y != 950 {
		t.Fatalf("response = %+v, taps = %+v", response.Failure, backend.taps)
	}
}

func TestATapOnADialogThatBecameAnotherIsNotSent(t *testing.T) {
	for _, after := range [][]Element{
		{{Role: systemDialogRole, Label: "Allow location?", X: 10, Y: 10, Width: 300, Height: 400}, {Role: "button", Label: "Don't allow", X: 16, Y: 300, Width: 280, Height: 100}},
		{{Role: systemDialogRole, Label: "Allow photos?", X: 10, Y: 10, Width: 300, Height: 400}, {Role: "button", Label: "Don't allow", X: 16, Y: 100, Width: 280, Height: 100}, {Role: "button", Label: "Don't allow", X: 16, Y: 300, Width: 280, Height: 100}},
		{{Role: "button", Label: "Don't allow", X: 16, Y: 500, Width: 280, Height: 100}},
	} {
		backend := &screenBackend{screen: []Element{
			{Role: systemDialogRole, Label: "Allow photos?", X: 10, Y: 300, Width: 300, Height: 400},
			{Role: "button", Label: "Don't allow", X: 16, Y: 500, Width: 280, Height: 100},
		}}
		executor := &Executor{Backend: backend}
		printed := executor.Execute(context.Background(), Request{Op: "see"})
		backend.screen = after
		response := executor.Execute(context.Background(), Request{Op: "tap", Ref: printed.Elements[1].Ref, Expect: "Denied"})
		if response.Failure == nil || response.Failure.Code != "not_sent" || len(backend.sent) != 0 || len(response.Elements) == 0 {
			t.Fatalf("response = %+v, sent = %+v", response.Failure, backend.sent)
		}
	}
}

func TestATapOnADialogButtonThatStayedIsSentOnce(t *testing.T) {
	backend := &slidingDialog{}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	response := executor.Execute(context.Background(), Request{Op: "tap", Ref: printed.Elements[1].Ref})
	if response.Failure != nil || len(backend.taps) != 1 {
		t.Fatalf("response = %+v, taps = %+v", response.Failure, backend.taps)
	}
}
