package protocol

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type recoveringBackend struct {
	fakeBackend
	note string
	err  error
	ops  []string
	wait time.Duration
}

func (b *recoveringBackend) Recover(_ context.Context, op string) (string, error) {
	b.ops = append(b.ops, op)
	time.Sleep(b.wait)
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

func TestASlowRecoveryLeavesRoomForTheRequest(t *testing.T) {
	if after := RecoverLimit + longest(Request{Op: "see"}) + callMargin; after > CallLimit {
		t.Fatalf("a see can end after %s, when its caller has gone", after)
	}
	for _, test := range []struct {
		request Request
		took    time.Duration
		refused bool
	}{
		{Request{Op: "see"}, 50 * time.Millisecond, false},
		{Request{Op: "open", App: "com.example.app"}, 50 * time.Millisecond, true},
		{Request{Op: "wait", Label: "Save", Timeout: MaxWait}, 50 * time.Millisecond, true},
		{Request{Op: "run"}, 50 * time.Millisecond, true},
		// Nothing was missing, so nothing is refused.
		{Request{Op: "back"}, 0, false},
	} {
		sent := 0
		backend := &recoveringBackend{note: "It was started again.", wait: test.took}
		backend.call = func(_ context.Context, command Command) (Result, error) {
			if command.Op != "snapshot" {
				sent++
			}
			return fakeScreen("Save"), nil
		}
		// The caller's wait is just long enough for a see.
		e := &Executor{Backend: backend, quickRecovery: 20 * time.Millisecond, callLimit: longest(Request{Op: "see"}) + callMargin + time.Second}
		response := e.Execute(context.Background(), test.request)
		refused := response.Failure != nil && response.Failure.Code == "not_sent" && strings.Contains(response.Failure.Message, "too little time")
		if refused != test.refused || refused && (sent != 0 || !strings.Contains(response.Failure.Message, "started again")) {
			t.Errorf("%s: %+v after %d actions", test.request.Op, response.Failure, sent)
		}
	}
}
