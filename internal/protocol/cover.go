package protocol

import (
	"fmt"
	"strings"
)

// keyboardRole is the role a backend gives the software keyboard, and systemDialogRole the role of
// the line that starts a system dialog.
const (
	keyboardRole     = "keyboard"
	systemDialogRole = "system-dialog"
)

// aimFractions are the places tried along each side of an element, the middle first.
var aimFractions = []float64{0.5, 0.2, 0.8, 0.08, 0.92}

// aimMargins is how far a point other than the middle must stay from anything covering the
// element, by frame unit. Controls often take touches a little outside their frames.
var aimMargins = map[string]int{"point": 12, "px": 32}

func (e Element) containsPoint(x, y int) bool {
	return x >= e.X && x < e.X+e.Width && y >= e.Y && y < e.Y+e.Height
}

// shows reports whether the element shows at the point, inside the lists around it.
func (e Element) shows(x, y int) bool {
	if e.Seen.Cut == "" {
		return e.containsPoint(x, y)
	}
	return e.seenPart().containsPoint(x, y)
}

// seenPart is the element with the part that shows as its frame.
func (e Element) seenPart() Element {
	if e.Seen.Cut != "" {
		e.X, e.Y, e.Width, e.Height = e.Seen.X, e.Seen.Y, e.Seen.Width, e.Seen.Height
	}
	return e
}

func (e Element) isCut(side string) bool { return strings.Contains(e.Seen.Cut, side) }

// touchable is the element with the part to touch as its frame: what shows, without a margin along
// a cut side, because what is past the list's edge can take touches a little inside it. An element
// cut on two opposite sides is touched in the middle and needs no margin. ok is false if too
// little shows.
func (e Element) touchable(margin int) (part Element, ok bool) {
	part = e.seenPart()
	switch top, bottom := e.isCut("top"), e.isCut("bottom"); {
	case top && !bottom:
		part.Y += margin
		part.Height -= margin
	case bottom && !top:
		part.Height -= margin
	}
	switch left, right := e.isCut("left"), e.isCut("right"); {
	case left && !right:
		part.X += margin
		part.Width -= margin
	case right && !left:
		part.Width -= margin
	}
	return part, e.Seen.Cut == "" || part.Width > 0 && part.Height > 0
}

// within reports whether e is outer or inside it in the backend's tree.
func (e Element) within(outer Element) bool {
	return outer.Order > 0 && e.Order >= outer.Order && e.Order <= outer.End
}

// coverAt returns what would take a touch at the point instead of the target: the keyboard,
// or the topmost element painted after the target that takes touches.
func coverAt(screen []Element, target Element, x, y int) (Element, bool) {
	var top Element
	found := false
	for _, element := range screen {
		if element.Role == keyboardRole && element.containsPoint(x, y) && target.Order < element.Order {
			return element, true
		}
	}
	for _, element := range screen {
		if !element.Blocks || element.Order <= target.End || !element.shows(x, y) {
			continue
		}
		// Some trees list one control twice.
		if element.X == target.X && element.Y == target.Y && element.Width == target.Width && element.Height == target.Height {
			continue
		}
		if !found || element.Order > top.Order {
			top, found = element, true
		}
	}
	return top, found
}

// innerAt is the place in paint order of what takes a touch at the point inside the target, or 0.
func innerAt(screen []Element, target Element, x, y int) int {
	inner := 0
	for _, element := range screen {
		if element.Blocks && element.Order > target.Order && element.within(target) && element.shows(x, y) {
			inner = max(inner, element.Order)
		}
	}
	return inner
}

// aim picks the point to touch for the target: its middle, or if that is covered, another point
// that is clear and reaches the same thing. With no such point it returns what covers the middle, or
// nothing if the lists around the target leave too little of it.
func aim(screen []Element, target Element, margin int) (x, y int, cover Element, ok bool) {
	part, ok := target.touchable(margin)
	if !ok {
		return 0, 0, Element{}, false
	}
	centerX, centerY := part.X+part.Width/2, part.Y+part.Height/2
	if target.Order == 0 {
		return centerX, centerY, Element{}, true
	}
	cover, covered := coverAt(screen, target, centerX, centerY)
	if !covered {
		return centerX, centerY, Element{}, true
	}
	inner := innerAt(screen, target, centerX, centerY)
	for _, fy := range aimFractions {
		for _, fx := range aimFractions {
			x, y := part.X+int(float64(part.Width)*fx), part.Y+int(float64(part.Height)*fy)
			if clearAround(screen, target, x, y, margin) && innerAt(screen, target, x, y) == inner {
				return x, y, Element{}, true
			}
		}
	}
	return 0, 0, cover, false
}

type point struct{ x, y int }

// swipeFractions are how far along a ref's width a swipe over it starts and ends, the longest first.
var swipeFractions = [][2]float64{{0.85, 0.15}, {0.7, 0.1}, {0.55, 0.05}}

// swipePath picks a horizontal swipe over the target that starts on a clear part of it. With none
// it returns what covers the longest swipe's start.
func swipePath(screen []Element, target Element, direction string, margin int) (from, to point, cover Element, ok bool) {
	_, y, cover, clear := aim(screen, target, margin)
	if !clear {
		return point{}, point{}, cover, false
	}
	part, _ := target.touchable(margin)
	for index, fractions := range swipeFractions {
		start, end := fractions[0], fractions[1]
		if direction == "right" {
			start, end = 1-start, 1-end
		}
		from := point{part.X + int(float64(part.Width)*start), y}
		to := point{part.X + int(float64(part.Width)*end), y}
		blocking, blocked := Element{}, false
		if target.Order > 0 {
			blocking, blocked = coverAt(screen, target, from.x, from.y)
		}
		if !blocked {
			return from, to, Element{}, true
		}
		if index == 0 {
			cover = blocking
		}
	}
	return point{}, point{}, cover, false
}

const (
	// verticalTravel is the part of the screen's height a swipe up or down covers where there is
	// room, which is far enough to pull to refresh or drag a sheet closed, and verticalLeast the
	// least it may cover.
	verticalTravel = 0.5
	verticalLeast  = 0.25
	// verticalEdge is the part of the height at the top and bottom that a swipe up or down stays out
	// of, because the system takes swipes from there.
	verticalEdge = 0.08
)

func vertical(direction string) bool { return direction == "up" || direction == "down" }

func screenHeight(screen Result) int {
	if screen.Height > 0 {
		return screen.Height
	}
	height := 0
	for _, element := range screen.Elements {
		height = max(height, element.Y+element.Height)
	}
	return height
}

// verticalSwipePath picks a swipe up or down that starts on a clear part of the target: at its
// middle, or the next clear part with room to travel. clear is false when all of the target is covered,
// with what covers its middle, and room is false when no clear part has enough room.
// The swipe stays above limit.
func verticalSwipePath(screen Result, target Element, direction string, limit int) (from, to point, cover Element, clear, room bool) {
	margin := aimMargins[screen.FrameUnit]
	_, _, cover, clear = aim(screen.Elements, target, margin)
	if !clear {
		return point{}, point{}, cover, false, false
	}
	part, _ := target.touchable(margin)
	height := float64(screenHeight(screen))
	top, bottom := int(height*verticalEdge), min(int(height*(1-verticalEdge)), limit)
	for _, fy := range aimFractions {
		for _, fx := range aimFractions {
			start := point{part.X + int(float64(part.Width)*fx), part.Y + int(float64(part.Height)*fy)}
			if start.y < top || start.y > bottom {
				continue
			}
			middle := fx == aimFractions[0] && fy == aimFractions[0]
			if _, covered := coverAt(screen.Elements, target, start.x, start.y); target.Order > 0 && (covered || !middle && !clearAround(screen.Elements, target, start.x, start.y, margin)) {
				continue
			}
			end := max(start.y-int(height*verticalTravel), top)
			if direction == "down" {
				end = min(start.y+int(height*verticalTravel), bottom)
			}
			if max(end-start.y, start.y-end) >= int(height*verticalLeast) {
				return start, point{start.x, end}, Element{}, true, true
			}
		}
	}
	return point{}, point{}, Element{}, true, false
}

// clearAround reports whether nothing covers the target at the point or margin away from it.
func clearAround(screen []Element, target Element, x, y, margin int) bool {
	for _, dx := range []int{-margin, 0, margin} {
		for _, dy := range []int{-margin, 0, margin} {
			if _, blocked := coverAt(screen, target, x+dx, y+dy); blocked {
				return false
			}
		}
	}
	return true
}

func coveredFailure(screen Result, target, cover Element) Response {
	if _, ok := target.touchable(aimMargins[screen.FrameUnit]); !ok {
		return cutOffFailure(target)
	}
	if cover.Role == keyboardRole {
		return failure("not_sent", "%s is under the keyboard, so nothing was sent. Scroll it above the keyboard, or close the keyboard with hide-keyboard.", target.Ref)
	}
	return failure("not_sent", "%s is under %s, so nothing was sent. Scroll until it is clear, then use its new ref.", target.Ref, describeCover(screen.Elements, cover))
}

func cutOffFailure(target Element) Response {
	towards := "scroll down"
	switch {
	case target.isCut("bottom"):
	case target.isCut("top"):
		towards = "scroll up"
	case target.isCut("right"):
		towards = "swipe left on something in that list"
	case target.isCut("left"):
		towards = "swipe right on something in that list"
	}
	return failure("not_sent", "%s is cut off by the list it is in, with too little of it showing to touch, so nothing was sent. Bring it into view with %s, then try again.", target.Ref, towards)
}

// describeCover names an element by its own label or the first label inside it.
func describeCover(screen []Element, cover Element) string {
	label := cover.Label
	for _, element := range screen {
		if label != "" {
			break
		}
		if element.within(cover) {
			label = element.Label
		}
	}
	if label == "" {
		return "another control"
	}
	return fmt.Sprintf("%s %q", roleName(cover.Role), label)
}

// visible returns the element as it is printed: with the part that shows as its frame, and without
// the fields that only backends and hit testing use.
func (e Element) visible() Element {
	e = e.WithSeenFrame()
	e.Order, e.End, e.Blocks, e.Secret, e.Hidden = 0, 0, false, false, ""
	return e
}

// WithSeenFrame returns the element with the part that shows as its frame. An element that a list
// hides whole keeps its own frame, as it has no such part.
func (e Element) WithSeenFrame() Element {
	if e.Seen.Width > 0 && e.Seen.Height > 0 {
		e = e.seenPart()
	}
	e.Seen = Seen{}
	return e
}

// sameElements compares two reads by what they show, ignoring places in the tree.
func sameElements(a, b []Element) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index].visible() != b[index].visible() {
			return false
		}
	}
	return true
}
