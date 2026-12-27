package protocol

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

type recoveringBackend struct {
	fakeBackend
	note string
	err  error
	ops  []string
}

func (b *recoveringBackend) Recover(_ context.Context, op string) (string, error) {
	b.ops = append(b.ops, op)
	return b.note, b.err
}

func TestRecoveryComesBeforeTheRequest(t *testing.T) {
	sent := 0
	backend := &recoveringBackend{note: "It was slow."}
	backend.call = func(_ context.Context, command Command) (Result, error) {
		if command.Op != "snapshot" && command.Op != "screenshot" {
			sent++
		}
		return fakeScreen("Save"), nil
	}
	e := &Executor{Backend: backend}
	// A ref can't be known here and shot doesn't need the app, so neither waits for it.
	if failed := e.Execute(context.Background(), Request{Op: "tap", Ref: "e1"}).Failure; failed == nil || failed.Code != "stale_ref" {
		t.Fatalf("%+v", failed)
	}
	e.Execute(context.Background(), Request{Op: "shot", Path: "a.png"})
	if response := e.Execute(context.Background(), Request{Op: "see"}); response.Failure != nil || response.Note != "It was slow." {
		t.Fatalf("%+v", response)
	}
	if !slices.Equal(backend.ops, []string{"see"}) {
		t.Fatalf("recovered before %q", backend.ops)
	}
	backend.note, backend.err = "", errors.New("still stuck")
	failed := e.Execute(context.Background(), Request{Op: "tap", Ref: "e1"}).Failure
	if failed == nil || sent != 0 || !strings.Contains(failed.Message, "still stuck") || !strings.Contains(failed.Message, "Nothing was sent") {
		t.Fatalf("%+v after %d actions", failed, sent)
	}
}
