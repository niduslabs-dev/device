package protocol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// keyboardScreen shows a tall list, a row near the middle and, unless top is 0, a keyboard from top down.
func keyboardScreen(top int) Result {
	result := Result{FrameUnit: "px", Height: 2000, Elements: []Element{
		{Role: "list", Label: "List", Width: 1000, Height: 2000, Order: 1, End: 1, Blocks: true},
		{Role: "button", Label: "Row", X: 100, Y: 900, Width: 800, Height: 100, Order: 2, End: 2, Blocks: true},
	}}
	if top > 0 {
		result.Elements = append(result.Elements, Element{Role: keyboardRole, Y: top, Width: 1000, Height: 2000 - top, Order: 9, End: 9})
	}
	return result
}

// gestureAfter prints one screen, then sends the request with another one up.
func gestureAfter(t *testing.T, printed, now Result, request Request, label string) (Response, []Command) {
	t.Helper()
	screen := printed
	var sent []Command
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return screen, nil
		}
		sent = append(sent, command)
		return Result{Inert: true}, nil
	})}
	for _, element := range see(t, executor) {
		if label != "" && element.Label == label {
			request.Ref = element.Ref
		}
	}
	if label != "" && request.Ref == "" {
		t.Fatalf("%s has no ref", label)
	}
	screen = now
	return executor.Execute(context.Background(), request), sent
}

func TestGesturesStayAboveTheKeyboard(t *testing.T) {
	const top = 1300
	limit := top - keyboardGaps["px"]
	split := keyboardScreen(top)
	split.Elements = append(split.Elements, Element{Role: keyboardRole, X: 600, Y: 1200, Width: 400, Height: 300, Order: 10, End: 10})
	for _, now := range []struct {
		name   string
		screen Result
		limit  int
	}{{"docked", keyboardScreen(top), limit}, {"split", split, 1200 - keyboardGaps["px"]}, {"tall", keyboardScreen(1000), 1000 - keyboardGaps["px"]}} {
		for _, op := range []string{"scroll", "swipe"} {
			for _, direction := range []string{"up", "down", "left", "right"} {
				for _, label := range []string{"", "List"} {
					if op == "scroll" && (label != "" || !vertical(direction)) {
						continue
					}
					t.Run(fmt.Sprint(now.name, op, direction, label), func(t *testing.T) {
						// The keyboard opened after the screen was printed.
						response, sent := gestureAfter(t, keyboardScreen(0), now.screen, Request{Op: op, Direction: direction}, label)
						if response.Failure != nil || len(sent) != 1 {
							t.Fatalf("response %+v, sent %+v", response.Failure, sent)
						}
						got := sent[0]
						if got.X2 == 0 {
							// Only a swipe to the side through the middle may be left to the backend.
							if vertical(direction) || 1000 > now.limit {
								t.Fatalf("no points in %+v", got)
							}
							return
						}
						if got.Y > now.limit || got.Y2 > now.limit || got.Y < 0 || got.Y2 < 0 {
							t.Fatalf("%+v goes below %d", got, now.limit)
						}
						if vertical(direction) {
							if upward := got.Y2 < got.Y; upward != ((direction == "up") == (op == "swipe")) {
								t.Fatalf("%+v moves the wrong way", got)
							}
							if max(got.Y-got.Y2, got.Y2-got.Y) < 2000/4 {
								t.Fatalf("%+v is too short", got)
							}
						} else if (got.X2 > got.X) != (direction == "right") {
							t.Fatalf("%+v moves the wrong way", got)
						}
					})
				}
			}
		}
	}
}

func TestAGestureWithoutRoomAboveTheKeyboardSendsNothing(t *testing.T) {
	for _, test := range []struct {
		op, direction, label string
		top                  int
	}{
		{"scroll", "down", "", 600},
		{"scroll", "up", "", 600},
		{"swipe", "up", "", 600},
		{"swipe", "down", "", 600},
		{"swipe", "left", "", 300},
		{"swipe", "right", "", 1},
		{"swipe", "up", "List", 1},
		{"swipe", "left", "Row", 930},
		{"swipe", "right", "Row", 600},
		{"swipe", "up", "Row", 700},
		{"swipe", "down", "Row", 1300},
	} {
		t.Run(fmt.Sprint(test.op, test.direction, test.label, test.top), func(t *testing.T) {
			response, sent := gestureAfter(t, keyboardScreen(0), keyboardScreen(test.top), Request{Op: test.op, Direction: test.direction}, test.label)
			if response.Failure == nil || response.Failure.Code != "not_sent" || len(sent) != 0 {
				t.Fatalf("response %+v, sent %+v", response.Failure, sent)
			}
			if !strings.Contains(response.Failure.Message, "keyboard is in the way") || !strings.Contains(response.Failure.Message, "hide-keyboard") {
				t.Fatalf("message %q", response.Failure.Message)
			}
		})
	}
}

func TestAClosedKeyboardDoesNotMoveAGesture(t *testing.T) {
	for _, request := range []Request{{Op: "scroll", Direction: "down"}, {Op: "swipe", Direction: "up"}, {Op: "swipe", Direction: "left"}} {
		response, sent := gestureAfter(t, keyboardScreen(1200), keyboardScreen(0), request, "")
		if response.Failure != nil || len(sent) != 1 || !reflect.DeepEqual(sent[0], Command{Op: request.Op, Direction: request.Direction}) {
			t.Fatalf("response %+v, sent %+v", response.Failure, sent)
		}
	}
}

func TestTheKeyboardIsLookedForWithNothingPrinted(t *testing.T) {
	var sent []Command
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return keyboardScreen(1200), nil
		}
		sent = append(sent, command)
		return Result{Inert: true}, nil
	})}
	response := executor.Execute(context.Background(), Request{Op: "scroll", Direction: "down"})
	if response.Failure != nil || len(sent) != 1 || sent[0].Y == 0 || sent[0].Y > 1200 {
		t.Fatalf("response %+v, sent %+v", response.Failure, sent)
	}
}

func TestAGestureIsNotSentWhenTheKeyboardCannotBeLookedFor(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{errors.New("no window"), "not_sent"},
		{fmt.Errorf("%w: the screen is locked", ErrNotSent), "not_sent"},
		{ErrBackendStopped, "backend_stopped"},
	} {
		for _, request := range []Request{{Op: "scroll", Direction: "down"}, {Op: "swipe", Direction: "left"}, {Op: "swipe", Direction: "up", Ref: "e1"}} {
			sent, fails := 0, false
			executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
				if command.Op != "snapshot" {
					sent++
				} else if fails {
					return Result{}, test.err
				}
				return keyboardScreen(0), nil
			})}
			see(t, executor)
			fails = true
			response := executor.Execute(context.Background(), request)
			if response.Failure == nil || response.Failure.Code != test.code || sent != 0 {
				t.Fatalf("%v: response %+v, sent %d", test.err, response.Failure, sent)
			}
		}
	}
}

func TestTapsStillGoThroughWhenTheLastReadFails(t *testing.T) {
	sent, fails := 0, false
	executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op != "snapshot" {
			sent, fails = sent+1, false
		} else if fails {
			return Result{}, errors.New("no window")
		}
		return keyboardScreen(0), nil
	})}
	ref := see(t, executor)[0].Ref
	fails = true
	if response := executor.Execute(context.Background(), Request{Op: "tap", Ref: ref}); response.Failure != nil || sent != 1 {
		t.Fatalf("response %+v, sent %d", response.Failure, sent)
	}
}
