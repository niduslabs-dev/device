package protocol

import "strings"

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
		for _, previous := range kept {
			if element.Label != "" && previous.Label == element.Label && previous.contains(element) &&
				!actionableWithoutLabel(element.Role) {
				continue next
			}
		}
		kept = append(kept, element)
	}
	return kept
}
