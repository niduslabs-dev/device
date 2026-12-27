package protocol

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// textsBeside returns the texts in a control's row, the ones its printed Detail is taken from. It leaves
// out the software keyboard and what a password field holds.
func textsBeside(control Element, screen Result) []Element {
	return slices.DeleteFunc(labelsAlong(control, withoutKeys(screen.Elements)), func(element Element) bool {
		return !hasName(element, screen.Elements)
	})
}

// besides returns the elements in a control's row that have exactly this text.
func besides(control Element, screen Result, text string) []Element {
	return slices.DeleteFunc(textsBeside(control, screen), func(element Element) bool { return element.Label != oneLine(text) })
}

// withTexts lists controls, each with the texts beside it that the others don't have, or with all of them
// if there are none. The texts are whole, so that one can be copied. told is false if no text tells any apart.
func withTexts(controls []Element, screen Result) (list string, told bool) {
	texts := make([][]string, len(controls))
	for index, control := range controls {
		for _, element := range textsBeside(control, screen) {
			if !slices.Contains(texts[index], element.Label) {
				texts[index] = append(texts[index], element.Label)
			}
		}
	}
	described := make([]string, len(controls))
	for index, control := range controls {
		var own []string
		for _, text := range texts[index] {
			shared := false
			for other := range texts {
				shared = shared || other != index && slices.Contains(texts[other], text)
			}
			if !shared {
				own = append(own, strconv.Quote(text))
			}
		}
		told = told || len(own) > 0
		if len(own) == 0 {
			for _, text := range texts[index] {
				own = append(own, strconv.Quote(text))
			}
		}
		beside := "nothing beside it"
		if len(own) > 0 {
			beside = "beside " + strings.Join(own[:min(len(own), listedValues)], ", ")
		}
		described[index] = fmt.Sprintf("%s (%s)", quoted(control.Label), beside)
	}
	return listed(described), told
}

// severalNamed is the refusal for a step that fits several controls.
func severalNamed(request Request, name string, found []Element, screen Result) string {
	sameLabel := !slices.ContainsFunc(found, func(element Element) bool { return element.Label != found[0].Label })
	list, told := withTexts(found, screen)
	count := plural(len(found), "control", "controls")
	switch {
	case request.Beside != "":
		return fmt.Sprintf("%s %s have %q beside them, so nothing was sent: %s.", count, namedAs(request, name), oneLine(request.Beside), list)
	case request.Contains && !(sameLabel && told):
		labels := make([]string, len(found))
		for index, element := range found {
			labels[index] = quoted(element.Label)
		}
		return fmt.Sprintf("%q is in the labels of %s, so nothing was sent: %s. Use more of the label.", name, count, listed(labels))
	case request.Op == "taps" || !told:
		return fmt.Sprintf("%q is the label of %s, so nothing was sent.", name, count)
	}
	is := "is the label of"
	if request.Contains {
		is = "is in the labels of"
	}
	return fmt.Sprintf("%q %s %s, so nothing was sent: %s. To pick one, add --beside with a text that only it has.", name, is, count, list)
}

// noneBeside is the refusal for a step whose name fits controls that don't have its text beside them.
func noneBeside(request Request, name string, found []Element, screen Result) string {
	list, _ := withTexts(found, screen)
	return fmt.Sprintf("no control %s has %q beside it, so nothing was sent. On the screen: %s.", namedAs(request, name), oneLine(request.Beside), list)
}

func namedAs(request Request, name string) string {
	if request.Contains {
		return fmt.Sprintf("with %q in its label", name)
	}
	return fmt.Sprintf("labelled %q", name)
}
