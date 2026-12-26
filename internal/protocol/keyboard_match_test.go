package protocol

import (
	"slices"
	"testing"
)

const keyboardTop = 500

// withKeyboard adds a software keyboard with these keys to a screen, as iOS lists it. A word is a
// button and a character a plain key.
func withKeyboard(app []Element, keys ...string) []Element {
	screen := slices.Clone(app)
	for index := range screen {
		screen[index].Order, screen[index].End = index+1, index+1
	}
	first := len(screen) + 1
	screen = append(screen, Element{Role: keyboardRole, Y: keyboardTop, Width: 400, Height: 300, Order: first, End: first + len(keys)})
	for index, label := range keys {
		key := Element{
			Role: "xctest-20", Label: label, X: 40 * (index % 10), Y: keyboardTop + 50*(index/10), Width: 40, Height: 50,
			Order: first + 1 + index, End: first + 1 + index, Blocks: true,
		}
		if len(label) > 1 && label != "delete" && label != "space" {
			key.Role = "button"
		}
		screen = append(screen, key)
	}
	return screen
}

func keys(characters string, words ...string) []string {
	var labels []string
	for _, char := range characters {
		labels = append(labels, string(char))
	}
	return append(labels, words...)
}

var (
	letterKeys  = keys("qwertyuiopasdfghjklzxcvbnm", "shift", "delete", "Emoji", "space", "return")
	capitalKeys = keys("QWERTYUIOPASDFGHJKLZXCVBNM", "shift", "delete", "Emoji", "space", "return")
	numberKeys  = keys("1234567890", "Delete")
	symbolKeys  = keys("[]{}#%^*", "delete", "return")
)

func appLines(changes *Changes, result Result) (added, removed []string) {
	for _, element := range result.Elements {
		if element.Key == "" && slices.Contains(changes.Added, element.Ref) {
			added = append(added, element.Label)
		}
	}
	for _, element := range changes.Removed {
		if element.Key == "" {
			removed = append(removed, element.Label)
		}
	}
	return added, removed
}

func TestAKeyboardThatChangesLeavesTheAppsRefsAlone(t *testing.T) {
	// The last rows are under the keyboard, level with its keys.
	app := rows(0, "Name", "Save", "Cancel", "A", "B", "C", "D", "E", "F", "G", "Under", "Below")
	app[0].Role = "text-field"
	screens := map[string]struct {
		screen []Element
		shows  string
	}{
		"none":     {withKeyboard(app)[:len(app)], ""},
		"letters":  {withKeyboard(app, letterKeys...), keyboardLetters},
		"capitals": {withKeyboard(app, capitalKeys...), keyboardCapitals},
		"numbers":  {withKeyboard(app, numberKeys...), keyboardNumbers},
		"symbols":  {withKeyboard(app, symbolKeys...), keyboardSymbols},
		"no keys":  {withKeyboard(app), keyboardUp},
	}
	for from, was := range screens {
		for to, is := range screens {
			first, second := after(was.screen, is.screen, "")
			kept(t, first, second, "Name", "Save", "Cancel", "A", "B", "C", "D", "E", "F", "G", "Under", "Below")
			want := ""
			switch {
			case from == to:
			case is.shows == "":
				want = KeyboardClosed
			default:
				want = is.shows
			}
			c := second.Changes
			if c == nil || c.Unchanged != len(app) || c.Moved || c.Keyboard != want || second.Keyboard != is.shows {
				t.Errorf("%s to %s: keyboard %q, changes %+v", from, to, second.Keyboard, c)
				continue
			}
			if added, removed := appLines(c, second); len(added)+len(removed) != 0 {
				t.Errorf("%s to %s: added %q, removed %q", from, to, added, removed)
			}
		}
	}
}

func TestTextTypedInAnotherFieldLeavesTheRefsAlone(t *testing.T) {
	screen := func(value, category string) []Element {
		app := rows(0, "Close", "Save", "Add people", "Amount", "Name", "One", "Two", "Three", category, "Repeat")
		app[4].Role, app[4].Value = "text-field", value
		return app
	}
	first, second := after(withKeyboard(screen("", "General"), numberKeys...), withKeyboard(screen("Chair", "Furniture"), letterKeys...), "")
	if second.Changes == nil {
		t.Fatal("printed as a new screen")
	}
	kept(t, first, second, "Close", "Save", "Add people", "Amount", "Name")
	renumbered(t, first, second, "Furniture")
}

func TestAButtonBesideAFieldKeepsItsRefAsThePlaceholderGoes(t *testing.T) {
	screen := func(label, value string) []Element {
		return append(rows(0, "A", "B", "C"),
			Element{Role: "text-view", Label: label, Value: value, X: 0, Y: 300, Width: 250, Height: 40},
			Element{Role: "button", Label: "Send", X: 260, Y: 300, Width: 40, Height: 40})
	}
	first, second := after(screen("Write a message", ""), screen("", "hello"), "")
	kept(t, first, second, "A", "B", "C", "Send")
	// Another label that isn't a placeholder means another row.
	first, second = after(screen("To Alice", "hello"), screen("To Bob", "hello"), "")
	renumbered(t, first, second, "Send")
}

func TestTheSameKeyboardDoesNotMakeAnotherScreenTheSame(t *testing.T) {
	first, second := after(withKeyboard(rows(0, "Back", "A", "B", "C"), letterKeys...), withKeyboard(rows(0, "Back", "X", "Y", "Z"), letterKeys...), "")
	if second.Changes != nil {
		t.Fatalf("changes: %+v", second.Changes)
	}
	renumbered(t, first, second, "Back", "X", "return", "delete", "q")
	first, second = after(nil, withKeyboard(nil, letterKeys...), "")
	if second.Changes != nil || len(first.Elements) != 0 {
		t.Fatalf("a first screen of only a keyboard has changes: %+v", second.Changes)
	}
}

func TestRowsRecycledWhileTheKeyboardMovesAreRenumbered(t *testing.T) {
	card := func(name string, y int) []Element {
		return append(rows(0, "Home", "Explore", "Saved", "Profile", "Inbox", "Help"),
			row("text", name, y), row("text", "Online", y+50), row("button", "Follow", y+100), row("button", "Message", y+150))
	}
	for _, y := range []int{300, 340} {
		for _, screens := range [][2][]Element{
			{card("Alice", 300), withKeyboard(card("Bob", y), letterKeys...)},
			{withKeyboard(card("Alice", 300), letterKeys...), card("Bob", y)},
			{withKeyboard(card("Alice", 300), numberKeys...), withKeyboard(card("Bob", y), letterKeys...)},
		} {
			first, second := after(screens[0], screens[1], "")
			renumbered(t, first, second, "Bob", "Follow", "Message")
		}
	}
}

func TestWhatTheKeyboardPushedUp(t *testing.T) {
	fixed := []string{"A", "B", "C", "D", "E", "F", "G", "H"}
	move := func(elements []Element, by int, labels ...string) []Element {
		moved := slices.Clone(elements)
		for index := range moved {
			if slices.Contains(labels, moved[index].Label) {
				moved[index].Y += by
			}
		}
		return moved
	}
	form := append(rows(0, fixed...), row("text", "Total", 700), row("button", "Pay", 750))

	// Content that moved together is the same content, also when something else came.
	first, second := after(form, withKeyboard(append(move(form, -240, "Total", "Pay"), row("text", "Tip", 410)), letterKeys...), "")
	kept(t, first, second, append(fixed, "Total", "Pay")...)

	// One element that moved alone is the same one only if nothing else came or went.
	first, second = after(form, withKeyboard(move(form, -240, "Pay"), letterKeys...), "")
	kept(t, first, second, append(fixed, "Total", "Pay")...)
	changed := move(form, -240, "Pay")
	changed[0].Label = "Z"
	first, second = after(form, withKeyboard(changed, letterKeys...), "")
	renumbered(t, first, second, "Pay", "Z")
	kept(t, first, second, "H", "Total")

	// Growing around its middle is not moving.
	wide, narrow := slices.Clone(form), slices.Clone(form)
	narrow[9].X, narrow[9].Width, narrow[0].Label = 50, 200, "Z"
	first, second = after(wide, withKeyboard(narrow, letterKeys...), "")
	kept(t, first, second, "Pay")

	// Namesakes that moved can't be told apart.
	twins := func(by int) []Element {
		return append(rows(0, fixed...), row("button", "More", 500+by), row("button", "More", 570+by))
	}
	first, second = after(twins(0), withKeyboard(twins(-70), letterKeys...), "")
	kept(t, first, second, fixed...)
	for _, element := range second.Elements {
		if element.Label == "More" && slices.Contains(refs(first.Elements), element.Ref) {
			t.Errorf("a namesake that moved has %s from before", element.Ref)
		}
	}
	first, second = after(twins(0), withKeyboard(twins(0), letterKeys...), "")
	if !slices.Equal(refs(first.Elements), refs(second.Elements)[:len(first.Elements)]) {
		t.Errorf("namesakes that stayed were renumbered: %v", refs(second.Elements))
	}
}

func TestOnlyTheKeyboardsOwnPartsAreKeys(t *testing.T) {
	app := rows(0, "Name", "Save")
	screen := withKeyboard(append(app, row("button", "Under", keyboardTop+10)), append(letterKeys, "Paste as text")...)
	order := len(screen) + 1
	screen = append(screen,
		// A bar of the app above the keyboard, painted after it.
		Element{Role: "button", Label: "Hide", X: 300, Y: keyboardTop - 44, Width: 44, Height: 44, Order: order, End: order},
		Element{Role: "other", Label: typingPredictions, X: 0, Y: keyboardTop - 90, Width: 400, Height: 45, Order: order + 1, End: order + 1},
		Element{Role: "button", Label: "Hello", X: 0, Y: keyboardTop - 90, Width: 130, Height: 45, Order: order + 2, End: order + 2},
		// The strip below the keys is beside the keyboard in the tree.
		Element{Role: "button", Label: "Next keyboard", X: 8, Y: 730, Width: 69, Height: 69, Order: order + 3, End: order + 3},
		// The app's own button with such a name is above the keyboard.
		Element{Role: "button", Label: "Dictate", X: 300, Y: 300, Width: 44, Height: 44, Order: order + 4, End: order + 4})
	_, result := after(nil, screen, "")
	var app2, actions []string
	for _, element := range result.Elements {
		switch element.Key {
		case "":
			app2 = append(app2, element.Label)
		case KeyAction:
			actions = append(actions, element.Label)
		}
	}
	if want := []string{"Name", "Save", "Under", "Hide", "Dictate"}; !slices.Equal(app2, want) {
		t.Errorf("the app's: %q, want %q", app2, want)
	}
	if want := []string{"delete", "return", "Paste as text"}; !slices.Equal(actions, want) {
		t.Errorf("keys that act: %q, want %q", actions, want)
	}
	if len(result.Elements) != len(screen)-1 {
		t.Errorf("%d elements of %d", len(result.Elements), len(screen)-1)
	}
}

func TestAKeyKeepsItsRefByName(t *testing.T) {
	app := rows(0, "Name", "Save", "Cancel")
	first, second := after(withKeyboard(app, letterKeys...), withKeyboard(app, symbolKeys...), "")
	kept(t, first, second, "delete", "return")
	first, second = after(withKeyboard(app, letterKeys...), withKeyboard(app, capitalKeys...), "")
	kept(t, first, second, "delete", "return")
	renumbered(t, first, second, "Q")
	// A key with the name of the app's button leaves the button as it was.
	twin := append(rows(0, "Name", "Save", "Cancel", "return"), Element{Role: "text", Label: "Go back", X: 0, Y: 150, Width: 90, Height: 40})
	first, second = after(twin, withKeyboard(twin, letterKeys...), "")
	if ref := refOf(t, second, "return"); ref != refOf(t, first, "return") || second.Elements[3].Detail != "" {
		t.Errorf("the app's button: %+v", second.Elements[3])
	}
	// The app's button with the name of a key is another element.
	first, second = after(withKeyboard(app, "a", "return"), append(rows(0, "Name", "Save", "Cancel"), row("button", "return", 300)), "")
	renumbered(t, first, second, "return")
}
