package protocol

import (
	"slices"
	"strings"
)

// lineKey is what an element's printed line says, without its ref, the state of a toggle or
// whether it is selected, so that elements are told apart the same way in every state.
func (e Element) lineKey() string {
	name := e.Label
	if name == "" {
		name = "#" + e.ID
	}
	value := e.Value
	if isToggle(e.Role) {
		value = ""
	}
	return e.Role + "\x00" + name + "\x00" + value
}

// addDetails sets Detail on elements that would otherwise print the same line as another one: the
// first text within or beside the element that the others don't all have. raw is the screen the
// elements were compacted from.
func addDetails(elements []Element, raw []Element) {
	groups := map[string][]int{}
	for index, element := range elements {
		// A key with the name of a control of the app must not change what the control is called.
		key := element.Key + "\x00" + element.lineKey()
		groups[key] = append(groups[key], index)
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		texts := make([][]string, len(group))
		for position, index := range group {
			texts[position] = textsAlong(elements[index], raw)
		}
		for position, index := range group {
			for _, text := range texts[position] {
				shared := !slices.ContainsFunc(texts, func(other []string) bool { return !slices.Contains(other, text) })
				if !shared {
					elements[index].Detail = text
					break
				}
			}
		}
	}
}

// textsAlong lists the labels of elements whose middle is level with the row, from left to right.
// What is on a screen behind the row's doesn't count.
func textsAlong(row Element, raw []Element) []string {
	var texts []string
	for _, element := range labelsAlong(row, raw) {
		if !slices.Contains(texts, element.Label) {
			texts = append(texts, element.Label)
		}
	}
	return texts
}

// labelsAlong returns the elements that textsAlong goes by, with their labels on one line.
func labelsAlong(row Element, raw []Element) []Element {
	var along []Element
	for _, element := range raw {
		middle := element.Y + element.Height/2
		if !element.hasVisibleRect() || element.Height > 2*row.Height || element.Role == keyboardRole ||
			middle < row.Y || middle >= row.Y+row.Height {
			continue
		}
		element.Label = strings.Join(strings.Fields(element.Label), " ")
		if element.Label == "" || element.Label == row.Label || strings.Contains(element.Label, "scroll bar") || behind(element, row, raw) {
			continue
		}
		along = append(along, element)
	}
	slices.SortStableFunc(along, func(a, b Element) int { return a.X - b.X })
	return along
}

// behind reports whether the text is on a screen under the row's, such as the list that a sheet lies over:
// something that takes a touch is painted over the text and under the row.
func behind(text, row Element, raw []Element) bool {
	x, y := text.X+text.Width/2, text.Y+text.Height/2
	return slices.ContainsFunc(raw, func(sheet Element) bool {
		return sheet.Blocks && sheet.Order > text.End && sheet.Order < row.Order && sheet.shows(x, y)
	})
}
