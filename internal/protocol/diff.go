package protocol

import (
	"slices"
	"strings"
)

const (
	// newScreenShare is the share of the longer of two screens whose elements must still be there for
	// the second to be printed as changes to the first. Below it the second is printed in full, and
	// unless it was reached by scrolling, with new refs throughout.
	newScreenShare = 0.5
	// substitutionReach is how many elements before and after a match are searched for one that has
	// gone and one that is new, which is how a reused row with the same controls shows itself.
	substitutionReach = 3
)

// Changes says how a screen differs from the last printed one. The new and changed elements are in
// the result's Elements.
type Changes struct {
	Added     []string  `json:"added,omitempty"`
	Changed   []Change  `json:"changed,omitempty"`
	Removed   []Element `json:"removed,omitempty"`
	Unchanged int       `json:"unchanged"`
	// Moved is set when an element that kept its ref has another frame.
	Moved bool `json:"moved,omitempty"`
}

// Change is an element that kept its ref and reads differently, with what it read before.
type Change struct {
	Ref   string `json:"ref"`
	Label string `json:"label"`
	Value string `json:"value,omitempty"`
	// Selected is whether the element was selected before.
	Selected bool `json:"selected,omitempty"`
}

type identity struct{ role, label, id, detail string }

func (e Element) identity() identity { return identity{e.Role, e.Label, e.ID, e.Detail} }

func (e Element) sameFrame(other Element) bool {
	return e.X == other.X && e.Y == other.Y && e.Width == other.Width && e.Height == other.Height
}

func dialogLabel(elements []Element) string {
	for _, element := range elements {
		if element.Role == systemDialogRole {
			return systemDialogRole + element.Label
		}
	}
	return ""
}

// matchElements pairs the elements of a new screen with the elements of the last printed one that
// they certainly are. It returns, for each new element, the index of its old self or -1. Anything
// in doubt is left unpaired, because a paired element keeps its ref. raw and oldRaw are the screens
// the elements were compacted from, and scrolled is the direction of the scroll or swipe between
// the two, or empty.
func matchElements(old, oldRaw, elements, raw []Element, scrolled string) []int {
	matched := make([]int, len(elements))
	for index := range matched {
		matched[index] = -1
	}
	if len(old) == 0 || len(elements) == 0 || dialogLabel(old) != dialogLabel(elements) {
		return matched
	}

	oldGroups, groups := map[identity][]int{}, map[identity][]int{}
	for index, element := range old {
		oldGroups[element.identity()] = append(oldGroups[element.identity()], index)
	}
	for index, element := range elements {
		groups[element.identity()] = append(groups[element.identity()], index)
	}
	for index, element := range elements {
		was, is := oldGroups[element.identity()], groups[element.identity()]
		if len(was) == 1 && len(is) == 1 && slices.Equal(textsAlong(old[was[0]], oldRaw), textsAlong(element, raw)) {
			matched[index] = was[0]
		}
	}

	if scrolled != "" {
		// What scrolled moved together, and the way the scroll goes. An element that moved on its own
		// or the other way is another one with the same name.
		type offset struct{ x, y int }
		moved := map[offset]int{}
		for index, from := range matched {
			if from >= 0 {
				moved[offset{elements[index].X - old[from].X, elements[index].Y - old[from].Y}]++
			}
		}
		for index, from := range matched {
			if from < 0 || elements[index].sameFrame(old[from]) {
				continue
			}
			by := offset{elements[index].X - old[from].X, elements[index].Y - old[from].Y}
			along := map[string]bool{"down": by.y < 0, "up": by.y > 0, "left": by.x < 0, "right": by.x > 0}[scrolled]
			if moved[by] < 2 || !along {
				matched[index] = -1
			}
		}
	} else {
		// An element with an id of its own is still itself when only its label changes in place.
		taken := usedOld(matched, len(old))
		for index, element := range elements {
			if matched[index] >= 0 || element.ID == "" {
				continue
			}
			was, wasUnique := onlyWithID(old, element.ID)
			_, isUnique := onlyWithID(elements, element.ID)
			if wasUnique && isUnique && !taken[was] && old[was].Role == element.Role && old[was].sameFrame(element) {
				matched[index], taken[was] = was, true
			}
		}
		matchInPlace(matched, old, oldRaw, elements, raw)
	}

	// An element is gone or new only if nothing on the other screen reads the same. What tells it
	// apart from its namesakes can change without it being another element.
	reads := func(element Element) identity {
		return identity{role: element.Role, label: element.Label, id: element.ID}
	}
	wasRead, isRead := map[identity]bool{}, map[identity]bool{}
	for _, element := range old {
		wasRead[reads(element)] = true
	}
	for _, element := range elements {
		isRead[reads(element)] = true
	}
	gone, fresh := make([]bool, len(old)), make([]bool, len(elements))
	for index, element := range old {
		gone[index] = !isRead[reads(element)]
	}
	for index, element := range elements {
		fresh[index] = matched[index] < 0 && !wasRead[reads(element)]
	}
	for _, from := range matched {
		if from >= 0 {
			gone[from] = false
		}
	}
	var doubtful []int
	for index, from := range matched {
		if from < 0 || (isField(elements[index].Role) && elements[index].X == old[from].X && elements[index].Y == old[from].Y && elements[index].Height == old[from].Height) ||
			isInertText(elements[index], raw) {
			continue
		}
		before := anyOf(gone, from-substitutionReach, from) && anyOf(fresh, index-substitutionReach, index)
		after := anyOf(gone, from+1, from+1+substitutionReach) && anyOf(fresh, index+1, index+1+substitutionReach)
		if before || after {
			doubtful = append(doubtful, index)
		}
	}
	for _, index := range doubtful {
		matched[index] = -1
	}

	if scrolled == "" {
		matchDuplicates(matched, old, oldRaw, elements, raw, oldGroups, groups)
		if len(doubtful) == 0 {
			matchChangedText(matched, old, oldRaw, elements, raw)
		}
	}

	// A scroll is still the same screen however little of it is left. Anything else that keeps this
	// little is another screen, where an element with the same name is another element.
	if scrolled == "" && newScreen(matched, len(old)) {
		for index := range matched {
			matched[index] = -1
		}
	}
	return matched
}

// matchInPlace pairs elements that are exactly where they were, with the same name and the same
// texts beside them, whatever tells them apart from namesakes elsewhere. It also pairs a text field
// that stayed put while something appeared or went beside it, which can change its width, or whose
// placeholder left its label as text was typed.
func matchInPlace(matched []int, old, oldRaw, elements, raw []Element) {
	taken := usedOld(matched, len(old))
	for index, element := range elements {
		if matched[index] >= 0 {
			continue
		}
		field := isField(element.Role)
		// A control in the place of a namesake can be another row's that moved up.
		if !field && !((element.Role == "text" || element.Role == "other") && takesNoTouch(element, raw)) {
			continue
		}
		same := func(a, b Element) bool {
			if a.Role != b.Role || a.ID != b.ID || a.Label != b.Label && !(field && (placeholderWent(a, b) || placeholderWent(b, a))) {
				return false
			}
			if field {
				return a.X == b.X && a.Y == b.Y && a.Height == b.Height
			}
			return a.sameFrame(b)
		}
		was, wasCount := only(old, element, same)
		_, isCount := only(elements, element, same)
		if wasCount != 1 || isCount != 1 || taken[was] {
			continue
		}
		before, now := textsAlong(old[was], oldRaw), textsAlong(element, raw)
		if slices.Equal(before, now) || (field && (containsAll(before, now) || containsAll(now, before))) {
			matched[index], taken[was] = was, true
		}
	}
}

// placeholderWent reports whether an empty field and a filled one read as the same field whose label
// ends with its placeholder only while it is empty, as a multi-line field of React Native does on iOS.
func placeholderWent(empty, filled Element) bool {
	if empty.Value != "" || filled.Value == "" {
		return false
	}
	return filled.Label == "" || strings.HasPrefix(empty.Label, filled.Label+" ")
}

func only(elements []Element, like Element, same func(a, b Element) bool) (int, int) {
	found, count := -1, 0
	for index, element := range elements {
		if same(element, like) {
			found = index
			count++
		}
	}
	return found, count
}

func containsAll(texts, wanted []string) bool {
	return !slices.ContainsFunc(wanted, func(text string) bool { return !slices.Contains(texts, text) })
}

func isInertText(element Element, raw []Element) bool {
	return element.Role == "text" && takesNoTouch(element, raw)
}

// takesNoTouch reports whether an element is not a control and has no control under it.
func takesNoTouch(element Element, raw []Element) bool {
	if element.Blocks {
		return false
	}
	middle := point{element.X + element.Width/2, element.Y + element.Height/2}
	return !slices.ContainsFunc(raw, func(other Element) bool {
		return other.Blocks && middle.x >= other.X && middle.x < other.X+other.Width &&
			middle.y >= other.Y && middle.y < other.Y+other.Height
	})
}

// matchChangedText pairs a text that reads differently in the same place, when it is the only
// element of either screen without a partner and it takes no touch.
func matchChangedText(matched []int, old, oldRaw, elements, raw []Element) {
	taken := usedOld(matched, len(old))
	was, is := -1, -1
	for index := range old {
		if !taken[index] {
			if was >= 0 {
				return
			}
			was = index
		}
	}
	for index, from := range matched {
		if from < 0 {
			if is >= 0 {
				return
			}
			is = index
		}
	}
	if was < 0 || is < 0 {
		return
	}
	before, now := old[was], elements[is]
	if before.ID == now.ID && before.X == now.X && before.Y == now.Y && before.Height == now.Height &&
		isInertText(before, oldRaw) && isInertText(now, raw) {
		matched[is] = was
	}
}

func newScreen(matched []int, oldCount int) bool {
	kept := 0
	for _, from := range matched {
		if from >= 0 {
			kept++
		}
	}
	return float64(kept) < newScreenShare*float64(max(oldCount, len(matched)))
}

// matchDuplicates pairs elements that share their identity with others. They have only their place
// to go by, so they are paired only when nothing has gone from the screen and each is where it was.
func matchDuplicates(matched []int, old, oldRaw, elements, raw []Element, oldGroups, groups map[identity][]int) {
	taken := usedOld(matched, len(old))
	for index, element := range old {
		if !taken[index] && len(oldGroups[element.identity()]) == 1 {
			return
		}
	}
	for key, is := range groups {
		was := oldGroups[key]
		if len(is) < 2 || len(is) != len(was) {
			continue
		}
		same := true
		for position, index := range is {
			from := was[position]
			same = same && elements[index].sameFrame(old[from]) && slices.Equal(textsAlong(old[from], oldRaw), textsAlong(elements[index], raw))
		}
		if !same {
			continue
		}
		for position, index := range is {
			matched[index] = was[position]
		}
	}
}

func usedOld(matched []int, count int) []bool {
	taken := make([]bool, count)
	for _, from := range matched {
		if from >= 0 {
			taken[from] = true
		}
	}
	return taken
}

func onlyWithID(elements []Element, id string) (int, bool) {
	found, count := -1, 0
	for index, element := range elements {
		if element.ID == id {
			found = index
			count++
		}
	}
	return found, count == 1
}

func anyOf(set []bool, from, to int) bool {
	from = max(from, 0)
	return from < min(to, len(set)) && slices.Contains(set[from:min(to, len(set))], true)
}

// changesBetween describes elements, which already have their refs, against the old ones.
func changesBetween(old, elements []Element, matched []int) *Changes {
	changes := &Changes{}
	taken := usedOld(matched, len(old))
	for index, from := range matched {
		element := elements[index]
		switch {
		case from < 0:
			changes.Added = append(changes.Added, element.Ref)
			continue
		case element.Label != old[from].Label || element.Value != old[from].Value || element.Selected != old[from].Selected:
			changes.Changed = append(changes.Changed, Change{
				Ref: element.Ref, Label: old[from].Label, Value: old[from].Value, Selected: old[from].Selected,
			})
		default:
			changes.Unchanged++
		}
		changes.Moved = changes.Moved || !element.sameFrame(old[from])
	}
	for index, element := range old {
		if !taken[index] {
			changes.Removed = append(changes.Removed, element.visible())
		}
	}
	return changes
}
