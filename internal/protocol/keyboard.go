package protocol

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a Result's Keyboard says about the software keyboard. keyboardUp is for one whose keys can't be
// told, and KeyboardClosed is only for Changes.
const (
	keyboardLetters  = "letters"
	keyboardCapitals = "capitals"
	keyboardNumbers  = "numbers"
	keyboardSymbols  = "symbols"
	keyboardUp       = "up"
	KeyboardClosed   = "closed"
)

// Kinds of key, for an element's Key.
const (
	KeyPlain  = "plain"
	KeyAction = "action"
)

// plainButtons are the buttons of iOS's keyboard that only change the keyboard itself.
var plainButtons = []string{"shift", "emoji", "dictate", "next keyboard"}

// onlyKeys returns a test for elements of the software keyboard on a raw screen: what is inside it,
// the suggestions above it and the strip below its keys. Unlike OnKeyboard it leaves out what is only near the keyboard, which can be
// a control of the app.
func onlyKeys(raw []Element) func(Element) bool {
	inside := partOf(raw, func(e Element) bool { return e.Role == keyboardRole || e.Label == typingPredictions })
	return func(element Element) bool { return inside(element) || inStrip(element, raw) }
}

// inStrip reports whether the element is one of the buttons in the strip below iOS's keys. They are
// beside the keyboard in the tree but within its frame, which reaches the bottom of the screen.
func inStrip(element Element, raw []Element) bool {
	return element.Role == "button" && slices.Contains(plainButtons, strings.ToLower(element.Label)) &&
		slices.ContainsFunc(raw, func(part Element) bool {
			return part.Role == keyboardRole && element.Order > part.End && part.contains(element)
		})
}

// partOf returns a test for elements inside one that wanted picks. The bar of suggestions can be beside
// its words in the tree, so there the place on the screen counts too.
func partOf(raw []Element, wanted func(Element) bool) func(Element) bool {
	var parts []Element
	for _, element := range raw {
		if wanted(element) {
			parts = append(parts, element)
		}
	}
	return func(element Element) bool {
		return slices.ContainsFunc(parts, func(part Element) bool {
			return element.isInside(part) ||
				part.Label == typingPredictions && element.Order > 0 && element.Order >= part.Order && part.contains(element)
		})
	}
}

// withoutKeys is a raw screen without the parts of the software keyboard. The keyboard itself stays.
func withoutKeys(raw []Element) []Element {
	isKey := onlyKeys(raw)
	return slices.DeleteFunc(slices.Clone(raw), isKey)
}

// keyKind says what a key of the software keyboard is: KeyPlain for a character, a suggestion or a key
// that changes the keyboard itself, and KeyAction for return, done, next and delete, which act on the app.
// A button that isn't known counts as an action, so that it is printed.
func keyKind(key Element) string {
	label := strings.ToLower(key.Label)
	switch {
	case key.Label == typingPredictions:
		return KeyPlain
	case strings.EqualFold(key.Label, deleteKey) || strings.EqualFold(key.ID, deleteKey):
		return KeyAction
	case key.Role == "other" || key.Role == "button" && slices.Contains(plainButtons, label):
		return KeyPlain
	}
	return KeyAction
}

// markKeys sets Key on the elements that belong to the software keyboard of the raw screen.
func markKeys(elements, raw []Element) {
	isKey, isSuggestion := onlyKeys(raw), partOf(raw, func(e Element) bool { return e.Label == typingPredictions })
	for index := range elements {
		switch element := &elements[index]; {
		case isSuggestion(*element):
			element.Key = KeyPlain
		case isKey(*element):
			element.Key = keyKind(*element)
		}
	}
}

// keyboardShown says what the software keyboard of a raw screen shows, or "" when none is up.
func keyboardShown(raw []Element) string {
	if !slices.ContainsFunc(raw, func(element Element) bool { return element.Role == keyboardRole && element.hasVisibleRect() }) {
		return ""
	}
	isKey := onlyKeys(raw)
	var letters, small, digits, characters int
	for _, element := range raw {
		label := strings.TrimSpace(element.Label)
		if !isKey(element) || utf8.RuneCountInString(label) != 1 {
			continue
		}
		char, _ := utf8.DecodeRuneInString(label)
		characters++
		switch {
		case unicode.IsLetter(char):
			letters++
			if !unicode.IsUpper(char) {
				small++
			}
		case unicode.IsDigit(char):
			digits++
		}
	}
	switch {
	case characters == 0:
		return keyboardUp
	case letters > 1 && small == 0:
		return keyboardCapitals
	case letters > 1:
		return keyboardLetters
	case digits > 0:
		return keyboardNumbers
	}
	return keyboardSymbols
}

// keyboardFrames are the places of the software keyboard's parts, to see that it came, went or changed size.
func keyboardFrames(raw []Element) [][4]int {
	var frames [][4]int
	for _, element := range raw {
		if element.Role == keyboardRole && element.hasVisibleRect() {
			frames = append(frames, [4]int{element.X, element.Y, element.Width, element.Height})
		}
	}
	return frames
}
