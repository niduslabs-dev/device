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
		return failure("not_sent", "%s is under the keyboard, so nothing was sent. Scroll it above the keyboard or close the keyboard first.", target.Ref)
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
	e.Order, e.End, e.Blocks = 0, 0, false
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
