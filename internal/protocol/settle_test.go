package protocol

import (
	"context"
	"sync"
	"testing"
	"time"
)

// scriptedBackend shows whatever screen it is set to, and a tap changes it only after a delay.
type scriptedBackend struct {
	mu       sync.Mutex
	label    string
	after    string
	delay    time.Duration
	tappedAt time.Time
	taps     int
}

func (b *scriptedBackend) Call(_ context.Context, command Command) (Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch command.Op {
	case "snapshot":
		label := b.label
		if b.taps > 0 && time.Since(b.tappedAt) >= b.delay {
			label = b.after
		}
		return Result{Elements: []Element{{Role: "button", Label: label, X: 10, Y: 10, Width: 100, Height: 40}}}, nil
	case "tap":
		b.taps++
		b.tappedAt = time.Now()
	}
	return Result{}, nil
}

func (b *scriptedBackend) Close() error { return nil }

func TestSettleWaitsForATapWhenTheScreenChangedSinceItWasPrinted(t *testing.T) {
	backend := &scriptedBackend{label: "Loading", after: "Details", delay: 600 * time.Millisecond}
	executor := &Executor{Backend: backend}
	printed := executor.Execute(context.Background(), Request{Op: "see"})
	backend.mu.Lock()
	backend.label = "Open details"
	backend.mu.Unlock()

	response := executor.Execute(context.Background(), Request{Op: "tap", Ref: printed.Elements[0].Ref})
	if response.Failure != nil {
		t.Fatal(response.Failure)
	}
	if got := response.Elements[0].Label; got != "Details" {
		t.Fatalf("the tap printed %q, the screen from before it", got)
	}
}
