package protocol

import "fmt"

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
		if !element.Blocks || element.Order <= target.End || !element.containsPoint(x, y) {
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
		if element.Blocks && element.Order > target.Order && element.within(target) && element.containsPoint(x, y) {
			inner = max(inner, element.Order)
		}
	}
	return inner
}

// aim picks the point to touch for the target: its middle, or if that is covered, another point
// that is clear and reaches the same thing. With no such point it returns what covers the middle.
func aim(screen []Element, target Element, margin int) (x, y int, cover Element, ok bool) {
	centerX, centerY := target.X+target.Width/2, target.Y+target.Height/2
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
			x, y := target.X+int(float64(target.Width)*fx), target.Y+int(float64(target.Height)*fy)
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
	for index, fractions := range swipeFractions {
		start, end := fractions[0], fractions[1]
		if direction == "right" {
			start, end = 1-start, 1-end
		}
		from := point{target.X + int(float64(target.Width)*start), y}
		to := point{target.X + int(float64(target.Width)*end), y}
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
	height := float64(screenHeight(screen))
	top, bottom := int(height*verticalEdge), min(int(height*(1-verticalEdge)), limit)
	for _, fy := range aimFractions {
		for _, fx := range aimFractions {
			start := point{target.X + int(float64(target.Width)*fx), target.Y + int(float64(target.Height)*fy)}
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

func coveredFailure(screen []Element, target, cover Element) Response {
	if cover.Role == keyboardRole {
		return failure("not_sent", "%s is under the keyboard, so nothing was sent. Scroll it above the keyboard, or close the keyboard with hide-keyboard.", target.Ref)
	}
	return failure("not_sent", "%s is under %s, so nothing was sent. Scroll until it is clear, then use its new ref.", target.Ref, describeCover(screen, cover))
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

// visible returns the element without the fields that only backends and hit testing use.
func (e Element) visible() Element {
	e.Order, e.End, e.Blocks, e.Secret = 0, 0, false, false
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
