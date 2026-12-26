package main

import (
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestScreenText(t *testing.T) {
	long := protocol.Element{Ref: "e1", Role: "text", Label: "A paragraph that stays on the screen and is long enough to be worth leaving out of a diff"}
	added := protocol.Element{Ref: "e41", Role: "text", Label: "You won't get reminders"}
	toggle := protocol.Element{Ref: "e12", Role: "switch", Label: "Notifications", Value: "off"}
	elements := []protocol.Element{long, toggle, added}
	whole := elementLine(long) + "\n" + elementLine(toggle) + "\n" + elementLine(added) + "\n"
	for _, test := range []struct {
		name    string
		result  protocol.Result
		printed string
	}{
		{"full", protocol.Result{Elements: elements}, whole},
		{"a note", protocol.Result{Elements: elements, Note: "The system dialog is gone."}, "The system dialog is gone.\n" + whole},
		{"no change", protocol.Result{Elements: elements, Changes: &protocol.Changes{Unchanged: 3}}, "no change\n"},
		{"a note with no change", protocol.Result{Elements: elements, Note: "A note.", Changes: &protocol.Changes{Unchanged: 3}}, "A note.\nno change\n"},
		{"moved", protocol.Result{Elements: elements, Changes: &protocol.Changes{Unchanged: 3, Moved: true}}, "  moved, 3 unchanged\n"},
		{"changed and new", protocol.Result{Elements: elements, Changes: &protocol.Changes{
			Changed: []protocol.Change{{Ref: "e12", Label: "Notifications", Value: "on"}}, Added: []string{"e41"}, Unchanged: 1,
		}}, "~ e12  switch  \"Notifications\"  on → off\n+ e41  text  \"You won't get reminders\"\n  1 unchanged\n"},
		{"gone", protocol.Result{Elements: elements, Changes: &protocol.Changes{
			Removed: []protocol.Element{{Ref: "e9", Role: "button", Label: "Undo"}}, Unchanged: 3,
		}}, "- e9  button  \"Undo\"\n  3 unchanged\n"},
		{"longer than the screen", protocol.Result{Elements: []protocol.Element{toggle}, Changes: &protocol.Changes{
			Removed: []protocol.Element{long}, Unchanged: 1,
		}}, elementLine(toggle) + "\n"},
	} {
		if got := screenText(test.result); got != test.printed {
			t.Errorf("%s:\n%s\nwant:\n%s", test.name, got, test.printed)
		}
	}
}

func TestChangedLine(t *testing.T) {
	for _, test := range []struct {
		before protocol.Change
		now    protocol.Element
		want   string
	}{
		{protocol.Change{Label: "Play"}, protocol.Element{Ref: "e5", Role: "button", Label: "Pause"}, `e5  button  "Play" → "Pause"`},
		{protocol.Change{Label: "Name", Value: "a"}, protocol.Element{Ref: "e2", Role: "text-field", Label: "Name", Value: "abc"}, `e2  text-field  "Name"  = "a" → "abc"`},
		{protocol.Change{Value: "off"}, protocol.Element{Ref: "e3", Role: "switch", Value: "on", Detail: "Sound"}, `e3  switch  off → on  ("Sound")`},
	} {
		if got := changedLine(test.before, test.now); got != test.want {
			t.Errorf("got  %s\nwant %s", got, test.want)
		}
	}
}

func TestTabsPrintWhichOneIsSelected(t *testing.T) {
	tab := func(ref, label, value string) protocol.Element {
		return protocol.Element{Ref: ref, Role: "tab", Label: label, Value: value}
	}
	for want, line := range map[string]string{
		`e1  tab  "Friends"  selected`:     elementLine(tab("e1", "Friends", "selected")),
		`e2  tab  "Groups"`:                elementLine(tab("e2", "Groups", "")),
		`e2  tab  "Groups"  selected`:      changedLine(protocol.Change{Ref: "e2", Label: "Groups"}, tab("e2", "Groups", "selected")),
		`e1  tab  "Friends"  not selected`: changedLine(protocol.Change{Ref: "e1", Label: "Friends", Value: "selected"}, tab("e1", "Friends", "")),
	} {
		if line != want {
			t.Errorf("printed %s, want %s", line, want)
		}
	}
}

func TestSelectionPrintsAfterTheValue(t *testing.T) {
	element := func(role, label, value string, selected bool) protocol.Element {
		return protocol.Element{Ref: "e5", Role: role, Label: label, Value: value, Selected: selected}
	}
	was := func(label, value string, selected bool) protocol.Change {
		return protocol.Change{Ref: "e5", Label: label, Value: value, Selected: selected}
	}
	withDetail := element("button", "Open", "", true)
	withDetail.Detail = "$4.50"
	for _, test := range []struct{ got, want string }{
		{elementLine(element("button", "App Library Only", "", true)), `e5  button  "App Library Only"  selected`},
		{elementLine(element("switch", "Sound", "off", true)), `e5  switch  "Sound"  = "off"  selected`},
		{elementLine(element("text-field", "Name", "selected", false)), `e5  text-field  "Name"  = "selected"`},
		{elementLine(element("tab", "Friends", "selected", true)), `e5  tab  "Friends"  selected`},
		{elementLine(withDetail), `e5  button  "Open"  selected  ("$4.50")`},
		{changedLine(was("Dark", "", false), element("button", "Dark", "", true)), `e5  button  "Dark"  selected`},
		{changedLine(was("Dark", "", true), element("button", "Dark", "", false)), `e5  button  "Dark"  not selected`},
		{changedLine(was("Sound", "off", true), element("switch", "Sound", "on", true)), `e5  switch  "Sound"  off → on  selected`},
		{changedLine(was("Name", "a", true), element("text-field", "Name", "a", false)), `e5  text-field  "Name"  = "a"  not selected`},
		{changedLine(was("Play", "", true), element("button", "Pause", "", true)), `e5  button  "Play" → "Pause"  selected`},
		{changedLine(was("Friends", "selected", true), element("tab", "Friends", "", false)), `e5  tab  "Friends"  not selected`},
	} {
		if test.got != test.want {
			t.Errorf("printed %s, want %s", test.got, test.want)
		}
	}
}

func TestTheKeyboardIsOneLine(t *testing.T) {
	name := protocol.Element{Ref: "e1", Role: "text-field", Label: "Name"}
	letter := protocol.Element{Ref: "e2", Role: "other", Label: "q", Key: protocol.KeyPlain}
	enter := protocol.Element{Ref: "e3", Role: "button", Label: "return", Key: protocol.KeyAction}
	done := protocol.Element{Ref: "e4", Role: "button", Label: "Done", Key: protocol.KeyAction}
	open, closed := []protocol.Element{name, letter, enter}, []protocol.Element{name}
	whole := "e1  text-field  \"Name\"\nkeyboard: letters\ne3  button  \"return\"\n"
	for _, test := range []struct {
		name    string
		result  protocol.Result
		printed string
	}{
		{"the whole screen", protocol.Result{Elements: open, Keyboard: "letters"}, whole},
		{"only a keyboard", protocol.Result{Elements: []protocol.Element{letter}, Keyboard: "letters"}, "(nothing readable on screen)\nkeyboard: letters\n"},
		{"it came up on Android", protocol.Result{Elements: closed, Keyboard: "up", Changes: &protocol.Changes{Unchanged: 1, Keyboard: "up"}}, "keyboard: up\n  1 unchanged\n"},
		{"it closed", protocol.Result{Elements: closed, Changes: &protocol.Changes{
			Unchanged: 1, Removed: []protocol.Element{letter, enter}, Keyboard: protocol.KeyboardClosed,
		}}, "e1  text-field  \"Name\"\nkeyboard: closed\n"},
		{"only plain keys changed", protocol.Result{Elements: open, Keyboard: "letters", Changes: &protocol.Changes{
			Unchanged: 1, Added: []string{"e2"}, Removed: []protocol.Element{letter},
		}}, "no change\n"},
		{"another key that acts", protocol.Result{Elements: []protocol.Element{name, letter, done}, Keyboard: "letters", Changes: &protocol.Changes{
			Unchanged: 1, Added: []string{"e4"}, Removed: []protocol.Element{enter},
		}}, "- e3  button  \"return\"\n+ e4  button  \"Done\"\n  1 unchanged\n"},
	} {
		if got := screenText(test.result); got != test.printed {
			t.Errorf("%s:\n%s\nwant:\n%s", test.name, got, test.printed)
		}
	}
}
