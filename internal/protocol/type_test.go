package protocol

import (
	"context"
	"strings"
	"testing"
)

type screenBackend struct {
	screen []Element
	sent   []Command
}

func (b *screenBackend) Call(_ context.Context, command Command) (Result, error) {
	if command.Op == "snapshot" {
		return Result{Elements: b.screen}, nil
	}
	b.sent = append(b.sent, command)
	return Result{Inert: true}, nil
}

func (b *screenBackend) Close() error { return nil }

func TestTypeOnAButtonInsideAFieldSendsNothing(t *testing.T) {
	backend := &screenBackend{screen: []Element{
		{Role: "text-field", Label: "Search", Value: "abc", X: 16, Y: 100, Width: 340, Height: 44},
		{Role: "button", Label: "Clear text", X: 326, Y: 108, Width: 28, Height: 28},
	}}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	response := executor.Execute(context.Background(), Request{Op: "type", Ref: printed.Elements[1].Ref, Text: "zzz"})
	if response.Failure == nil || response.Failure.Code != "not_sent" || len(backend.sent) != 0 {
		t.Fatalf("response = %+v, sent = %+v", response.Failure, backend.sent)
	}
	if message := response.Failure.Message; !strings.Contains(message, "inside the text field e1") || strings.Contains(message, "zzz") {
		t.Fatalf("message = %q", message)
	}
}

// notingBackend answers every action with a note.
type notingBackend struct{ screenBackend }

func (b *notingBackend) Call(ctx context.Context, command Command) (Result, error) {
	result, err := b.screenBackend.Call(ctx, command)
	if command.Op != "snapshot" {
		result.Note = "This text was logged."
	}
	return result, err
}

func TestTypePassesOnTheBackendsNote(t *testing.T) {
	backend := &notingBackend{screenBackend{screen: []Element{
		{Role: "text-field", Label: "Search", X: 16, Y: 100, Width: 340, Height: 44},
	}}}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	response := executor.Execute(context.Background(), Request{Op: "type", Ref: printed.Elements[0].Ref, Text: "zzz"})
	if response.Failure != nil || response.Note != "This text was logged." {
		t.Fatalf("failure = %+v, note = %q", response.Failure, response.Note)
	}
}

func TestATapIsRefusedWhenASystemDialogAppearedSinceTheScreenWasPrinted(t *testing.T) {
	backend := &screenBackend{screen: []Element{{Role: "button", Label: "Save", X: 16, Y: 100, Width: 340, Height: 44}}}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	backend.screen = []Element{
		{Role: "system-dialog", Label: "Allow notifications?", X: 10, Y: 10, Width: 300, Height: 300},
		{Role: "button", Label: "Allow", X: 16, Y: 100, Width: 340, Height: 44},
	}
	response := executor.Execute(context.Background(), Request{Op: "tap", Ref: printed.Elements[0].Ref})
	if response.Failure == nil || response.Failure.Code != "not_sent" || len(backend.sent) != 0 {
		t.Fatalf("response = %+v, sent = %+v", response.Failure, backend.sent)
	}
}
