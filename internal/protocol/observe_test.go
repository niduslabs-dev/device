package protocol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

type observedApp struct {
	screen  Result
	sendErr error
	reads   int
}

func (a *observedApp) Call(_ context.Context, command Command) (Result, error) {
	if command.Op == "snapshot" {
		a.reads++
		return a.screen, nil
	}
	return Result{}, a.sendErr
}

func (a *observedApp) Close() error { return nil }

func TestObserved(t *testing.T) {
	button := Element{Role: "button", Label: "Go", X: 0, Y: 100, Width: 100, Height: 40, Order: 1, End: 1, Blocks: true}
	field := Element{Role: "text-field", Label: "Pin", Value: "1234", X: 0, Y: 200, Width: 100, Height: 40, Order: 2, End: 2, Secret: true}
	screen := Result{App: "app", Window: "7", FrameUnit: "px", Elements: []Element{button, field}}
	for name, test := range map[string]struct {
		request Request
		err     error
		sent    bool
		before  bool
	}{
		"tap":             {Request{Op: "tap", Ref: "e1"}, nil, true, true},
		"unknown outcome": {Request{Op: "tap", Ref: "e1"}, errors.New("lost"), true, true},
		"not sent":        {Request{Op: "tap", Ref: "e1"}, fmt.Errorf("%w: no", ErrNotSent), false, true},
		"unsupported":     {Request{Op: "back"}, ErrUnsupported, false, true},
		"expect":          {Request{Op: "tap", Ref: "e1", Expect: "Gone"}, errors.New("lost"), true, false},
		"scroll":          {Request{Op: "scroll", Direction: "down"}, nil, true, true},
		"swipe on a ref":  {Request{Op: "swipe", Ref: "e1", Direction: "left"}, nil, true, true},
		"set":             {Request{Op: "set", Setting: Appearance, Value: "dark"}, nil, true, true},
		"stop":            {Request{Op: "stop"}, nil, true, false},
		"stale ref":       {Request{Op: "tap", Ref: "e9"}, nil, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			counts := map[bool]int{}
			for _, observe := range []bool{false, true} {
				app := &observedApp{screen: screen}
				e := Executor{Backend: app, Observe: observe}
				e.Execute(context.Background(), Request{Op: "see"})
				app.sendErr, app.reads = test.err, 0
				e.Execute(context.Background(), test.request)
				got := e.Observed()
				if !observe {
					if !reflect.DeepEqual(got, Observed{}) {
						t.Fatalf("observed without being asked: %+v", got)
					}
					counts[false] = min(app.reads, 1)
					continue
				}
				counts[true] = min(app.reads, 1)
				if got.Printed == nil || got.Printed.Shown[0].Ref != "e1" || !got.Printed.Shown[1].Secret || got.Printed.Window != "7" {
					t.Fatalf("printed: %+v", got.Printed)
				}
				if got.Sent != test.sent || (got.Before != nil) != test.before {
					t.Fatalf("got %+v", got)
				}
				if got.Before != nil && (!got.Before.Shown[1].Secret || got.Before.Raw[0].Order != 1) {
					t.Fatalf("before: %+v", got.Before)
				}
				if test.request.Op == "tap" && got.Sent && (got.X != 50 || got.Y != 120) {
					t.Fatalf("point: %+v", got)
				}
				if test.request.Op == "swipe" && (got.X == got.X2 || got.Y == 0) {
					t.Fatalf("points: %+v", got)
				}
			}
			if counts[false] != counts[true] {
				t.Fatalf("observing changed the reads: %v", counts)
			}
		})
	}
}

// A refused touch on a dialog that changed prints the new screen, and shows what was read before.
func TestObservedInADialog(t *testing.T) {
	dialog := func(label string) Result {
		return Result{Elements: []Element{
			{Role: systemDialogRole, Label: "Allow?", Width: 300, Height: 300},
			{Role: "button", Label: label, X: 10, Y: 100, Width: 100, Height: 40, Order: 1, End: 1, Blocks: true},
		}}
	}
	app := &observedApp{screen: dialog("Yes")}
	e := Executor{Backend: app, Observe: true}
	ref := e.Execute(context.Background(), Request{Op: "see"}).Elements[1].Ref
	app.screen = dialog("Always")
	if response := e.Execute(context.Background(), Request{Op: "tap", Ref: ref}); response.Failure == nil {
		t.Fatal("the tap was not refused")
	}
	got := e.Observed()
	if got.Sent || got.Printed.Shown[1].Label != "Yes" || got.Before.Shown[1].Label != "Always" || got.After == nil || got.After.Shown[1].Label != "Always" {
		t.Fatalf("got %+v", got)
	}
}
