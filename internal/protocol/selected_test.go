package protocol

import (
	"slices"
	"testing"
)

func TestSelectionIsMarkedOnce(t *testing.T) {
	element := func(role, label string, order, end int, selected, blocks bool) Element {
		return Element{
			Role: role, Label: label, Order: order, End: end, Selected: selected, Blocks: blocks,
			X: 10, Y: 10 + 10*order, Width: 100, Height: 10 * (end - order + 1),
		}
	}
	toggle := element("radio", "Night", 1, 1, true, true)
	toggle.Value = "on"
	for _, test := range []struct {
		name string
		raw  []Element
		want []string
	}{
		{"the text in a selected row", []Element{
			element("button", "Indian Rupee", 1, 2, true, true), element("text", "INR", 2, 2, true, false),
			element("button", "Euro", 3, 4, false, true), element("text", "EUR", 4, 4, false, false),
		}, []string{"Indian Rupee"}},
		{"a selected row with no label", []Element{
			element("android.view.View", "", 1, 4, true, true), element("android.view.View", "", 2, 4, true, false),
			element("text", "Title", 3, 3, true, false), element("text", "Summary", 4, 4, true, false),
		}, []string{"Title"}},
		{"a control in a selected card", []Element{
			element("button", "Card", 1, 3, true, true), element("button", "Weekly", 2, 2, true, true),
			element("button", "Monthly", 3, 3, false, true),
		}, []string{"Card", "Weekly"}},
		{"text selected on its own", []Element{
			element("cell", "Row", 1, 2, false, true), element("text", "One", 2, 2, true, false),
		}, []string{"One"}},
		{"a repeated label that is dropped", []Element{
			element("cell", "Dark", 1, 2, false, true), element("button", "Dark", 2, 2, true, true),
		}, []string{"Dark"}},
		{"a key", []Element{
			element(keyboardRole, "", 1, 3, false, false), element("button", "shift", 2, 2, true, true),
		}, nil},
		{"a toggle that is on", []Element{toggle}, nil},
	} {
		var got []string
		for _, element := range compact(test.raw) {
			if element.Selected {
				got = append(got, element.Label)
			}
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: marked %q, want %q", test.name, got, test.want)
		}
	}
}

func TestAChangedSelectionIsAChange(t *testing.T) {
	screen := func(selected string) []Element {
		var elements []Element
		for index, label := range []string{"Add to Home Screen", "App Library Only"} {
			elements = append(elements, Element{
				Ref: []string{"e4", "e5"}[index], Role: "button", Label: label, Selected: label == selected,
				Blocks: true, Order: index + 1, End: index + 1, Y: 50 * index, Width: 370, Height: 50,
			})
		}
		return elements
	}
	old, now := screen("Add to Home Screen"), screen("App Library Only")
	if sameElements(old, now) {
		t.Error("screens with another selection count as the same")
	}
	changes := changesBetween(old, now, matchElements(old, old, now, now, ""))
	want := []Change{{Ref: "e4", Label: "Add to Home Screen", Selected: true}, {Ref: "e5", Label: "App Library Only"}}
	if !slices.Equal(changes.Changed, want) || changes.Unchanged != 0 || len(changes.Added)+len(changes.Removed) != 0 {
		t.Errorf("changes: %+v", changes)
	}
}
