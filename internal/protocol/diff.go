package protocol

import "slices"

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
		if from < 0 || (isField(elements[index].Role) && elements[index].sameFrame(old[from])) {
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
		case element.Label != old[from].Label || element.Value != old[from].Value:
			changes.Changed = append(changes.Changed, Change{Ref: element.Ref, Label: old[from].Label, Value: old[from].Value})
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
