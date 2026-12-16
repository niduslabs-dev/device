package protocol

import (
	"context"
	"fmt"
	"testing"
)

type keyboardBackend struct {
	up   bool
	sent int
}

func (b *keyboardBackend) Call(_ context.Context, command Command) (Result, error) {
	switch command.Op {
	case "snapshot":
		elements := []Element{{Role: "text-field", Label: "Note", X: 10, Y: 10, Width: 100, Height: 40}}
		if b.up {
			elements = append(elements, Element{Role: "button", Label: "return", X: 10, Y: 600, Width: 100, Height: 40})
		}
		return Result{Elements: elements}, nil
	case "hide-keyboard":
		if !b.up {
			return Result{}, fmt.Errorf("%w: no keyboard is up", ErrNotSent)
		}
		b.up = false
		b.sent++
	default:
		return Result{}, fmt.Errorf("unexpected %s", command.Op)
	}
	return Result{}, nil
}

func (b *keyboardBackend) Close() error { return nil }

func TestHideKeyboard(t *testing.T) {
	backend := &keyboardBackend{up: true}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	response := executor.Execute(context.Background(), Request{Op: "hide-keyboard"})
	if response.Failure != nil || backend.sent != 1 || len(response.Elements) != 1 {
		t.Fatalf("response = %+v, sent = %d", response, backend.sent)
	}
	again := executor.Execute(context.Background(), Request{Op: "hide-keyboard"})
	if again.Failure != nil || again.Text != "No keyboard is up, so nothing was sent." || backend.sent != 1 {
		t.Fatalf("response = %+v, sent = %d", again, backend.sent)
	}
	// With no keyboard nothing changed, so the printed refs still work.
	if _, ok := executor.resolve(printed.Elements[0].Ref); !ok {
		t.Fatal("the field lost its ref")
	}
}
