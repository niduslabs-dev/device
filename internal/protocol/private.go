package protocol

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// privateDot stands for one character of a private field's text, as Android and iOS show it.
	privateDot = "•"
	// leastRepeated is the shortest private text that is also looked for inside longer ones.
	leastRepeated = 3
)

// HiddenText is private text that stays in memory. Printing it, also as part of an element, gives nothing.
type HiddenText string

func (HiddenText) Format(fmt.State, rune) {}

// call is the only way to the backend's Call. What private fields hold is hidden here, before anything is
// compared, printed or put in a message.
func (e *Executor) call(ctx context.Context, command Command) (Result, error) {
	result, err := e.Backend.Call(ctx, command)
	result.Elements = hidePrivate(result.Elements)
	return result, err
}

// hidePrivate returns a raw screen without the text of its private fields. Platforms don't always mask it:
// Android gives the real text of a password field on a web page. A field keeps one dot for each character,
// so that it reads as filled and a new length shows. What was there is kept in Hidden, for the trail.
func hidePrivate(raw []Element) []Element {
	if !slices.ContainsFunc(raw, Element.Private) {
		return raw
	}
	screen, isKey := slices.Clone(raw), onlyKeys(raw)
	var gone []string
	for at, field := range raw {
		if !field.Private() {
			continue
		}
		own := &screen[at]
		if !isField(roleName(field.Role)) {
			// What isn't a field has its text as its label.
			own.hide(field.Label + " " + field.Value)
			own.Label, own.Value = dots(field.Label), dots(field.Value)
			gone = append(gone, field.Label)
			continue
		}
		own.hide(field.Value)
		own.Value = dots(field.Value)
		known := field.Value
		if isDots(known) {
			known = ""
		}
		if repeatsPrivate(field.Label, known) {
			own.Label = ""
		}
		for index, element := range raw {
			if element.Private() || element.Role == systemDialogRole {
				continue
			}
			label, value := inPrivate(element, field, known, isKey(element))
			if label {
				gone = append(gone, element.Label)
				screen[index].hide(element.Label)
				screen[index].Label = ""
			}
			if value {
				screen[index].hide(element.Value)
				screen[index].Value = dots(element.Value)
			}
		}
	}
	for index := range screen {
		// A system dialog is named by its first text.
		if dialog := &screen[index]; dialog.Role == systemDialogRole && dialog.Label != "" && slices.Contains(gone, dialog.Label) {
			dialog.Label = "System dialog"
		}
	}
	return screen
}

// inPrivate reports whether the label and the value of an element inside a private field, or of a suggestion
// of the keyboard, have the field's text or a part of it. known is that text, or empty if the platform masked
// it. Then nothing can be told, and what is there stays: a Compose field often has its name there.
func inPrivate(element, field Element, known string, key bool) (label, value bool) {
	if known == "" || !key && !element.isInside(field) && !field.contains(element) {
		return false, false
	}
	holds := func(text string) bool {
		part := text != "" && !element.Blocks && !key && strings.Contains(oneLine(known), oneLine(text))
		return part || repeatsPrivate(text, known)
	}
	return holds(element.Label), holds(element.Value)
}

func (e *Element) hide(text string) {
	e.Hidden = HiddenText(strings.TrimSpace(string(e.Hidden) + " " + text))
}

// repeatsPrivate reports whether a text has a private one in it.
func repeatsPrivate(text, private string) bool {
	text, private = oneLine(text), oneLine(private)
	return private != "" && (text == private || utf8.RuneCountInString(private) >= leastRepeated && strings.Contains(text, private))
}

func dots(text string) string { return strings.Repeat(privateDot, utf8.RuneCountInString(text)) }

// isDots reports whether a value is already masked by the platform.
func isDots(text string) bool { return strings.Trim(text, "•●∙*") == "" }

// hiddenSince returns the element as it was before, without its text if the field is private by now.
func hiddenSince(before, now Element) Element {
	if now.Private() {
		before.Value = dots(before.Value)
	}
	return before
}
