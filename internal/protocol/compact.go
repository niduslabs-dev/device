package protocol

import (
	"slices"
	"strings"
)

var androidRoles = map[string]string{
	"TextView":    "text",
	"Button":      "button",
	"ImageButton": "button",
	"EditText":    "text-field",
	"Switch":      "switch",
	"CheckBox":    "checkbox",
	"RadioButton": "radio",
	"ImageView":   "image",
	"SeekBar":     "slider",
}

func roleName(role string) string {
	if role == "" || strings.HasPrefix(role, "xctest-") {
		return "other"
	}
	if dot := strings.LastIndexByte(role, '.'); dot >= 0 {
		if name, ok := androidRoles[role[dot+1:]]; ok {
			return name
		}
		return "other"
	}
	return role
}

func actionableWithoutLabel(role string) bool {
	switch role {
	case "text-field", "secure-text-field", "text-view", "search-field", "switch", "checkbox", "radio", "slider":
		return true
	}
	return false
}

func isToggle(role string) bool {
	switch role {
	case "switch", "checkbox", "radio":
		return true
	}
	return false
}

// toggleValues are the words for the states iOS gives as digits.
var toggleValues = map[string]string{"0": "off", "1": "on"}

func isField(role string) bool {
	switch role {
	case "text-field", "secure-text-field", "text-view", "search-field":
		return true
	}
	return false
}

// fieldAround finds the text field that a published element which is not itself a field sits inside.
func fieldAround(published []Element, element Element) (Element, bool) {
	if isField(element.Role) {
		return Element{}, false
	}
	for _, other := range published {
		if isField(other.Role) && other.contains(element) {
			return other, true
		}
	}
	return Element{}, false
}

func (e Element) contains(other Element) bool {
	return other.X >= e.X && other.Y >= e.Y &&
		other.X+other.Width <= e.X+e.Width && other.Y+other.Height <= e.Y+e.Height
}

// compact keeps the elements an agent can read or act on: labelled ones and unlabelled controls,
// without scroll bars or repeats of a label inside the element that already carries it.
func compact(raw []Element) []Element {
	var kept []Element
next:
	for _, element := range raw {
		if !element.hasVisibleRect() {
			continue
		}
		element.Role = roleName(element.Role)
		if word, ok := toggleValues[element.Value]; ok && isToggle(element.Role) {
			element.Value = word
		}
		element.Label = strings.Join(strings.Fields(element.Label), " ")
		if element.Label == "" && !actionableWithoutLabel(element.Role) {
			continue
		}
		if element.Role == "window" || strings.Contains(element.Label, "scroll bar") {
			continue
		}
		for index, previous := range kept {
			if element.Label != "" && previous.Label == element.Label && previous.contains(element) &&
				!actionableWithoutLabel(element.Role) {
				kept[index].Selected = previous.Selected || element.Selected
				continue next
			}
		}
		kept = append(kept, element)
	}
	dropRedundantSelection(kept, raw)
	return kept
}

// dropRedundantSelection leaves one element marked of a selected view and the text inside it, and
// none of the keyboard's keys: shift is selected while it is on, which changes as text is typed. A
// toggle that is on says so in its value.
// Android marks everything inside a selected view as selected, and the view itself is not printed
// when it has no label. A control keeps its mark, because it can be selected on its own.
func dropRedundantSelection(kept, raw []Element) {
	keyboard := slices.IndexFunc(raw, func(element Element) bool { return element.Role == keyboardRole })
	for index := range kept {
		element := &kept[index]
		if isToggle(element.Role) && element.Value == "on" || keyboard >= 0 && element.isInside(raw[keyboard]) {
			element.Selected = false
		}
		if !element.Selected || element.Blocks {
			continue
		}
		outer := slices.IndexFunc(raw, func(other Element) bool { return other.Selected && element.isInside(other) })
		if outer < 0 {
			continue
		}
		if slices.ContainsFunc(kept[:index], func(other Element) bool {
			return other.Selected && (other.Order == raw[outer].Order || other.isInside(raw[outer]))
		}) {
			element.Selected = false
		}
	}
}

// isInside reports whether the element is below other in the screen's tree.
func (e Element) isInside(other Element) bool { return e.Order > other.Order && e.Order <= other.End }
