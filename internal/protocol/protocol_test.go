package protocol

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeBackend struct {
	call func(context.Context, Request) (Result, error)
}

func (b fakeBackend) Call(ctx context.Context, request Request) (Result, error) {
	return b.call(ctx, request)
}

func (b fakeBackend) Close() error { return nil }

func TestUnsupportedMutation(t *testing.T) {
	r := &Executor{Backend: fakeBackend{call: func(context.Context, Request) (Result, error) {
		return Result{}, fmt.Errorf("fill: %w", ErrUnsupported)
	}}}
	_, failed := r.Execute(context.Background(), Request{Op: "fill"})
	if failed == nil || failed.Code != "unsupported" {
		t.Fatalf("expected an unsupported operation, got %v", failed)
	}
}

func fakeSnapshot(label string) Result {
	return Result{FrameUnit: "px", Elements: []Element{
		{Label: label, X: 10, Y: 20, Width: 20, Height: 20},
	}}
}

func TestVerifiedTapPublishesOnlyFreshRefs(t *testing.T) {
	var operations []string
	r := &Executor{Backend: fakeBackend{call: func(_ context.Context, request Request) (Result, error) {
		operations = append(operations, request.Op)
		switch request.Op {
		case "snapshot":
			if len(operations) < 4 {
				return fakeSnapshot("Open"), nil
			}
			return fakeSnapshot("Details"), nil
		case "tap":
			if request.X != 20 || request.Y != 30 || request.Ref != "" || request.Expect != "" {
				t.Fatalf("unexpected dispatched tap: %#v", request)
			}
			return Result{}, nil
		default:
			t.Fatalf("unexpected operation: %s", request.Op)
			return Result{}, nil
		}
	}}}
	ctx := context.Background()
	first, failed := r.Execute(ctx, Request{Op: "snapshot"})
	if failed != nil {
		t.Fatal(failed)
	}
	baseline, failed := r.Execute(ctx, Request{Op: "snapshot"})
	if failed != nil {
		t.Fatal(failed)
	}
	_, failed = r.Execute(ctx, Request{Op: "tap", Ref: first.Elements[0].Ref, Expect: "Details"})
	if failed == nil || failed.Code != "stale_ref" || len(operations) != 2 {
		t.Fatalf("old reference reached backend: %v, %v", failed, operations)
	}
	_, failed = r.Execute(ctx, Request{Op: "tap", Ref: baseline.Elements[0].Ref, Expect: "Open"})
	if failed == nil || failed.Code != "expect_already_visible" || len(operations) != 2 {
		t.Fatalf("expected label was already visible: %v, %v", failed, operations)
	}
	after, failed := r.Execute(ctx, Request{Op: "tap", Ref: baseline.Elements[0].Ref, Expect: "Details"})
	if failed != nil {
		t.Fatal(failed)
	}
	if len(operations) != 4 || after.Elements[0].Label != "Details" || after.Elements[0].Ref == baseline.Elements[0].Ref {
		t.Fatalf("unexpected tap result: %#v, %v", after, operations)
	}
}

func TestVerifiedTapNeverDispatchesTwice(t *testing.T) {
	for _, test := range []struct {
		name     string
		tapError error
		code     string
	}{
		{name: "dispatch lost", tapError: errors.New("lost response"), code: "outcome_unknown"},
		{name: "label missing", code: "result_unseen"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var taps int
			r := &Executor{Backend: fakeBackend{call: func(ctx context.Context, request Request) (Result, error) {
				if request.Op == "tap" {
					taps++
					return Result{}, test.tapError
				}
				<-ctx.Done()
				return Result{}, ctx.Err()
			}}}
			ref := r.Publish(fakeSnapshot("Open")).Elements[0].Ref
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
			defer cancel()
			_, failed := r.Execute(ctx, Request{Op: "tap", Ref: ref, Expect: "Details"})
			if taps != 1 || failed == nil || failed.Code != test.code {
				t.Fatalf("got %d taps and %v", taps, failed)
			}
			_, failed = r.Execute(context.Background(), Request{Op: "tap", Ref: ref, Expect: "Details"})
			if taps != 1 || failed == nil || failed.Code != "stale_ref" {
				t.Fatalf("reference survived the mutation: got %d taps and %v", taps, failed)
			}
		})
	}
}

func TestDecodeRequestKeepsZeroCoordinates(t *testing.T) {
	request, err := DecodeRequest(strings.NewReader(`{"op":"tap","x":0,"y":5}`))
	if err != nil || request.X != 0 || request.Y != 5 {
		t.Fatalf("got %#v, %v", request, err)
	}
	if _, err = DecodeRequest(strings.NewReader(`{"op":"tap","x":0,"y":5} {}`)); err == nil {
		t.Fatal("accepted a second JSON request")
	}
}
