package protocol

import (
	"context"
	"errors"
)

// View is one screen for the trail: Raw as the backend read it, and Shown the elements that are
// printed, with their refs if it was printed.
type View struct {
	App    string
	Window string
	Unit   string
	Raw    []Element
	Shown  []Element
}

// Observed is what the last request saw and touched. Its elements must not be changed.
type Observed struct {
	// Printed is the last printed screen when the request came in, Before the screen as read just
	// before the action, and After the screen printed since. Each is nil when there was none.
	Printed, Before, After *View
	// Sent is set once an action was handed to the backend. All points are 0 when the backend
	// picks them itself.
	Sent         bool
	X, Y, X2, Y2 int
	// Taps is what each of the request's targets stood for, once all of them were found.
	Taps []ObservedTap
}

// ObservedTap is an element that a run of taps is about, and the point on it.
type ObservedTap struct {
	Ref  string
	X, Y int
	// Key is set for a key of the software keyboard that isn't on the printed screen, so has no ref.
	Key bool
}

func viewOf(screen Result, shown []Element) *View {
	return &View{App: screen.App, Window: screen.Window, Unit: screen.FrameUnit, Raw: screen.Elements, Shown: shown}
}

// Observed returns what the last Execute saw and touched. It is empty unless Observe is set.
func (e *Executor) Observed() Observed {
	if !e.Observe {
		return Observed{}
	}
	return e.observed
}

func (e *Executor) observeBefore(screen Result) {
	if e.Observe {
		e.observed.Before = viewOf(screen, compact(screen.Elements))
	}
}

// act hands an action to the backend. An action that may have reached the device counts as sent.
func (e *Executor) act(ctx context.Context, command Command) (Result, error) {
	e.observed.X, e.observed.Y, e.observed.X2, e.observed.Y2 = command.X, command.Y, command.X2, command.Y2
	result, err := e.Backend.Call(ctx, command)
	e.observed.Sent = !errors.Is(err, ErrNotSent) && !errors.Is(err, ErrUnsupported)
	return result, err
}

// Private reports whether an element is a password field or could be one.
func (e Element) Private() bool { return e.Secret || e.Role == "secure-text-field" }

// IsField reports whether a printed role is a text field.
func IsField(role string) bool { return isField(role) }

// Contains reports whether other lies wholly within the element's frame.
func (e Element) Contains(other Element) bool { return e.contains(other) }

// OnKeyboard reports whether the element is part of the software keyboard on the raw screen, or of
// the suggestions above it. An app's element that the keyboard only covers was painted before it.
func OnKeyboard(element Element, raw []Element, unit string) bool {
	for _, part := range raw {
		suggestions := part.Label == typingPredictions
		if part.Role != keyboardRole && !suggestions {
			continue
		}
		if element.isInside(part) || suggestions && part.contains(element) {
			return true
		}
		gap := 0
		if part.Role == keyboardRole {
			gap = keyboardGaps[unit]
		}
		if element.Order >= part.Order &&
			element.X < part.X+part.Width && element.X+element.Width > part.X &&
			element.Y < part.Y+part.Height && element.Y+element.Height > part.Y-gap {
			return true
		}
	}
	return false
}

// typingPredictions is the label of iOS's bar of suggestions.
const typingPredictions = "Typing Predictions"
