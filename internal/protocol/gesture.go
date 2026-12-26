package protocol

import (
	"context"
	"errors"
	"math"
)

// The ends of a scroll or swipe that has no ref, as parts of the screen's height. The backends use
// the same ones when they pick the points.
const (
	scrollTop    = 0.3
	scrollBottom = 0.7
	swipeTop     = 0.25
	swipeBottom  = 0.75
	// swipeLeft and swipeRight are the ends of a swipe to the side, as parts of the width.
	swipeLeft  = 0.15
	swipeRight = 0.85
)

// keyboardGaps is how far above the keyboard's reported top a gesture stays, by frame unit. iOS can
// draw a bar of suggestions above the frame it reports for the keyboard.
var keyboardGaps = map[string]int{"point": 56, "px": 32}

func isGesture(op string) bool { return op == "scroll" || op == "swipe" }

// gestureLimit is the lowest place a gesture may touch while the keyboard is up. A split keyboard
// has several parts, and the highest one counts. up is false when no keyboard is on the screen.
func gestureLimit(screen Result) (limit int, up bool) {
	top := math.MaxInt
	for _, element := range screen.Elements {
		if element.Role == keyboardRole && element.hasVisibleRect() {
			top, up = min(top, element.Y), true
		}
	}
	return top - keyboardGaps[screen.FrameUnit], up
}

func screenWidth(screen Result) int {
	width := 0
	for _, element := range screen.Elements {
		width = max(width, element.X+element.Width)
	}
	return width
}

// aboveKeyboard gives a gesture without a ref points above limit. A gesture whose usual path is
// already above it is returned as it is, for the backend to pick the points. ok is false when there
// is too little room.
func aboveKeyboard(command Command, screen Result, limit int) (_ Command, ok bool) {
	height, width := float64(screenHeight(screen)), float64(screenWidth(screen))
	edge := int(height * verticalEdge)
	if command.Op == "swipe" && !vertical(command.Direction) {
		if int(height/2) <= limit {
			return command, true
		}
		if limit-edge < edge {
			return command, false
		}
		y := (edge + limit) / 2
		command.X, command.Y, command.X2, command.Y2 = int(width*swipeRight), y, int(width*swipeLeft), y
		if command.Direction == "right" {
			command.X, command.X2 = command.X2, command.X
		}
		return command, true
	}
	top, bottom := int(height*swipeTop), int(height*swipeBottom)
	upward := command.Direction == "up"
	if command.Op == "scroll" {
		top, bottom = int(height*scrollTop), int(height*scrollBottom)
		upward = command.Direction == "down"
	}
	if bottom <= limit {
		return command, true
	}
	least := int(height * verticalLeast)
	bottom = limit
	top = max(min(top, bottom-least), edge)
	if bottom-top < least {
		return command, false
	}
	command.X, command.X2 = int(width/2), int(width/2)
	command.Y, command.Y2 = top, bottom
	if upward {
		command.Y, command.Y2 = bottom, top
	}
	return command, true
}

// swipeOnRef picks the points of a swipe that starts on the element of the last printed screen.
func (e *Executor) swipeOnRef(command Command, element Element) (Command, Response, bool) {
	var from, to point
	var cover Element
	var clear bool
	if vertical(command.Direction) {
		var room bool
		from, to, cover, clear, room = verticalSwipePath(e.screen, element, command.Direction, math.MaxInt)
		if clear && !room {
			return command, failure("not_sent", "%s is too close to the edge of the screen to swipe %s from, so nothing was sent. Swipe from another ref, or without one.", element.Ref, command.Direction), false
		}
	} else {
		from, to, cover, clear = swipePath(e.screen.Elements, element, command.Direction, aimMargins[e.screen.FrameUnit])
	}
	if !clear {
		return command, coveredFailure(e.screen, element, cover), false
	}
	command.X, command.Y, command.X2, command.Y2 = from.x, from.y, to.x, to.y
	return command, Response{}, true
}

// swipeOnRefAbove picks the points again, on the part of the element above limit, so that the whole
// swipe stays there.
func (e *Executor) swipeOnRefAbove(command Command, element Element, limit int) (Command, bool) {
	if element.Y >= limit {
		return command, false
	}
	element.Height = min(element.Height, limit-element.Y)
	element.Seen.Height = min(element.Seen.Height, limit-element.Seen.Y)
	var from, to point
	clear, room := false, true
	if vertical(command.Direction) {
		from, to, _, clear, room = verticalSwipePath(e.screen, element, command.Direction, limit)
	} else {
		from, to, _, clear = swipePath(e.screen.Elements, element, command.Direction, aimMargins[e.screen.FrameUnit])
	}
	if !clear || !room {
		return command, false
	}
	command.X, command.Y, command.X2, command.Y2 = from.x, from.y, to.x, to.y
	return command, true
}

// clearOfKeyboard reads the screen and keeps a scroll or swipe above the keyboard, if one is up. With
// ok false nothing may be sent.
func (e *Executor) clearOfKeyboard(ctx context.Context, command Command, element Element) (_ Command, current Result, refusal Response, ok bool) {
	current, err := e.readBefore(ctx)
	switch {
	case errors.Is(err, ErrBackendStopped):
		return command, current, e.actionFailure(command.Op, err), false
	case errors.Is(err, ErrNotSent):
		return command, current, failure("not_sent", "%v", err), false
	case err != nil:
		return command, current, failure("not_sent", "%v: %v", ErrNotSent, err), false
	}
	if element.Ref != "" {
		if refusal, refused := dialogChanged(e.screen, current); refused {
			return command, current, refusal, false
		}
	}
	limit, up := gestureLimit(current)
	if !up {
		return command, current, Response{}, true
	}
	if element.Ref != "" {
		if command, ok = e.swipeOnRefAbove(command, element, limit); !ok {
			return command, current, failure("not_sent", "the keyboard is in the way of a swipe %s on %s, so nothing was sent. Close it with hide-keyboard first.", command.Direction, element.Ref), false
		}
		return command, current, Response{}, true
	}
	if command, ok = aboveKeyboard(command, current, limit); !ok {
		return command, current, failure("not_sent", "the keyboard is in the way: it leaves too little room to %s %s above it, so nothing was sent. Close it with hide-keyboard first.", command.Op, command.Direction), false
	}
	return command, current, Response{}, true
}
