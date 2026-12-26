package protocol

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func row(role, label string, y int) Element {
	return Element{Role: role, Label: label, X: 0, Y: y, Width: 300, Height: 40}
}

// rows lays out one full-width button per label, 50 apart, from top.
func rows(top int, labels ...string) []Element {
	elements := make([]Element, len(labels))
	for index, label := range labels {
		elements[index] = row("button", label, top+50*index)
	}
	return elements
}

// after publishes two reads in turn and returns both results.
func after(before, now []Element, scrolled string) (Result, Result) {
	e := &Executor{}
	first := e.publish(Result{Elements: before}, printed{}, "")
	return first, e.publish(Result{Elements: now}, e.last(), scrolled)
}

func refOf(t *testing.T, result Result, label string) string {
	t.Helper()
	for _, element := range result.Elements {
		if element.Label == label {
			return element.Ref
		}
	}
	t.Fatalf("no element %q in %+v", label, result.Elements)
	return ""
}

func refs(elements []Element) []string {
	out := make([]string, len(elements))
	for index, element := range elements {
		out[index] = element.Ref
	}
	return out
}

func kept(t *testing.T, first, second Result, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if was, is := refOf(t, first, label), refOf(t, second, label); was != is {
			t.Errorf("%q went from %s to %s", label, was, is)
		}
	}
}

func renumbered(t *testing.T, first, second Result, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if ref := refOf(t, second, label); slices.Contains(refs(first.Elements), ref) {
			t.Errorf("%q has %s, a ref from the screen before", label, ref)
		}
	}
}

func TestAnUnchangedScreenKeepsEveryRef(t *testing.T) {
	first, second := after(rows(0, "A", "B", "C"), rows(0, "A", "B", "C"), "")
	kept(t, first, second, "A", "B", "C")
	if c := second.Changes; c == nil || c.Unchanged != 3 || c.Moved || len(c.Added)+len(c.Removed)+len(c.Changed) != 0 {
		t.Fatalf("changes: %+v", c)
	}
}

func TestAToggleKeepsItsRefAndShowsItsStates(t *testing.T) {
	screen := func(value string) []Element {
		elements := rows(0, "A", "B", "C")
		toggle := row("switch", "Notifications", 200)
		toggle.Value = value
		return append(elements, toggle)
	}
	for _, states := range [][2]string{{"on", "off"}, {"1", "0"}} {
		first, second := after(screen(states[0]), screen(states[1]), "")
		kept(t, first, second, "Notifications")
		want := []Change{{Ref: "e4", Label: "Notifications", Value: "on"}}
		if !slices.Equal(second.Changes.Changed, want) || second.Elements[3].Value != "off" || second.Changes.Unchanged != 3 {
			t.Fatalf("changes: %+v", second.Changes)
		}
	}
}

func TestUnlabelledTogglesAreToldApartWhateverTheirStates(t *testing.T) {
	screen := func(sound, haptics string) []Element {
		return []Element{
			{Role: "text", Label: "Sound", X: 0, Y: 100, Width: 200, Height: 40},
			{Role: "switch", ID: "switch", Value: sound, X: 220, Y: 100, Width: 60, Height: 40},
			{Role: "text", Label: "Haptics", X: 0, Y: 200, Width: 200, Height: 40},
			{Role: "switch", ID: "switch", Value: haptics, X: 220, Y: 200, Width: 60, Height: 40},
		}
	}
	first, second := after(screen("on", "off"), screen("on", "on"), "")
	if !slices.Equal(refs(first.Elements), refs(second.Elements)) {
		t.Fatalf("refs changed: %v, %v", first.Elements, second.Elements)
	}
	if second.Elements[1].Detail != "Sound" || second.Elements[3].Detail != "Haptics" {
		t.Fatalf("details: %+v", second.Elements)
	}
	if len(second.Changes.Changed) != 1 || second.Changes.Changed[0].Ref != "e4" {
		t.Fatalf("changes: %+v", second.Changes)
	}
}

func TestAFieldsNewTextIsAChange(t *testing.T) {
	screen := func(value string) []Element {
		field := row("text-field", "Name", 0)
		field.Value = value
		return append([]Element{field}, rows(100, "Save", "Cancel")...)
	}
	first, second := after(screen("a"), screen("abc"), "")
	kept(t, first, second, "Name", "Save", "Cancel")
	if !slices.Equal(second.Changes.Changed, []Change{{Ref: "e1", Label: "Name", Value: "a"}}) {
		t.Fatalf("changes: %+v", second.Changes)
	}
}

func TestANewLabelInPlaceIsAChangeOnlyWithAnIDOfItsOwn(t *testing.T) {
	screen := func(label, id string) []Element {
		button := row("button", label, 300)
		button.ID = id
		return append(rows(0, "A", "B", "C", "D"), button)
	}
	first, second := after(screen("Play", "play"), screen("Pause", "play"), "")
	if refOf(t, second, "Pause") != refOf(t, first, "Play") {
		t.Fatalf("the button was renumbered: %+v", second)
	}
	if !slices.Equal(second.Changes.Changed, []Change{{Ref: "e5", Label: "Play"}}) {
		t.Fatalf("changes: %+v", second.Changes)
	}
	first, second = after(screen("Play", ""), screen("Pause", ""), "")
	renumbered(t, first, second, "Pause")
	first, second = after(screen("Play", "play"), screen("Pause", "play"), "down")
	renumbered(t, first, second, "Pause")
}

func TestASharedIDDoesNotCarryARefToANewLabel(t *testing.T) {
	screen := func(last string) []Element {
		elements := rows(0, "A", "B", "C", "D", "E", last)
		elements[4].ID, elements[5].ID = "title", "title"
		return elements
	}
	first, second := after(screen("Alice"), screen("Bob"), "")
	renumbered(t, first, second, "Bob")
}

func TestScrollingKeepsTheRefsOfUniqueRows(t *testing.T) {
	first, second := after(rows(100, "A", "B", "C", "D", "E"), rows(100, "B", "C", "D", "E", "F"), "down")
	kept(t, first, second, "B", "C", "D", "E")
	renumbered(t, first, second, "F")
	c := second.Changes
	if c == nil || !c.Moved || c.Unchanged != 4 || len(c.Added) != 1 || len(c.Removed) != 1 || c.Removed[0].Ref != "e1" {
		t.Fatalf("changes: %+v", c)
	}
}

func TestALongScrollIsPrintedInFullAndKeepsTheRefsThatStayed(t *testing.T) {
	first, second := after(rows(100, "A", "B", "C", "D", "E", "F"), rows(100, "E", "F", "G", "H", "I", "J"), "down")
	if second.Changes != nil {
		t.Fatalf("changes: %+v", second.Changes)
	}
	kept(t, first, second, "E", "F")
	renumbered(t, first, second, "G", "H", "I", "J")
}

func TestAnElementThatMovedAgainstTheScrollIsRenumbered(t *testing.T) {
	first, second := after(rows(100, "A", "B", "C", "D", "E"), rows(150, "A", "B", "C", "D", "E"), "down")
	renumbered(t, first, second, "A", "B", "C", "D", "E")
	first, second = after(rows(100, "A", "B", "C", "D", "E"), rows(150, "A", "B", "C", "D", "E"), "up")
	kept(t, first, second, "A", "B", "C", "D", "E")
}

func TestAnElementThatMovedOnItsOwnDuringAScrollIsRenumbered(t *testing.T) {
	before := rows(100, "A", "B", "C", "D", "E", "F", "Follow")
	now := rows(50, "A", "B", "C", "D", "E", "F", "Follow")
	now[6].Y = 700
	first, second := after(before, now, "down")
	kept(t, first, second, "A", "B", "C", "D", "E", "F")
	renumbered(t, first, second, "Follow")
}

func TestARecycledRowsControlIsRenumbered(t *testing.T) {
	card := func(name string) []Element {
		elements := rows(0, "Home", "Explore", "Messages", "Saved", "Profile")
		return append(elements,
			row("text", name, 300), row("text", "Online", 350), row("button", "Follow", 400),
			row("tab", "One", 500), row("tab", "Two", 550), row("tab", "Three", 600))
	}
	for _, scrolled := range []string{"", "down"} {
		first, second := after(card("Alice"), card("Bob"), scrolled)
		renumbered(t, first, second, "Bob", "Follow")
	}
}

func TestAControlBesideOtherTextIsRenumbered(t *testing.T) {
	screen := func(name string) []Element {
		return append(rows(0, "A", "B", "C", "D", "E", "F"),
			Element{Role: "button", Label: "Delete", X: 250, Y: 800, Width: 50, Height: 40},
			Element{Role: "text", Label: name, X: 0, Y: 800, Width: 200, Height: 40})
	}
	first, second := after(screen("Alice"), screen("Bob"), "")
	renumbered(t, first, second, "Delete", "Bob")
}

func TestReorderedUniqueRowsKeepTheirRefs(t *testing.T) {
	first, second := after(rows(0, "A", "B", "C", "D"), rows(0, "D", "A", "B", "C"), "")
	kept(t, first, second, "A", "B", "C", "D")
	if !second.Changes.Moved {
		t.Fatal("the reorder was not reported")
	}
}

func TestIdenticalRowsKeepTheirRefsOnlyWhileNothingGoes(t *testing.T) {
	more := func(y int) Element {
		return Element{Role: "button", Label: "More", X: 400, Y: y, Width: 40, Height: 40}
	}
	screen := func(extra []Element, ys ...int) []Element {
		elements := rows(0, "A", "B", "C", "D", "E", "F")
		for _, y := range ys {
			elements = append(elements, more(y))
		}
		return append(elements, extra...)
	}
	banner := []Element{row("text", "Saved", 900)}
	first, second := after(screen(nil, 600, 700), screen(banner, 600, 700), "")
	if !slices.Equal(refs(second.Elements[6:8]), refs(first.Elements[6:8])) {
		t.Fatalf("identical rows that stayed were renumbered: %+v", second.Elements)
	}

	for name, now := range map[string][]Element{
		"one removed":            screen(nil, 600),
		"one added":              screen(nil, 600, 700, 750),
		"moved":                  screen(nil, 620, 720),
		"something else removed": screen(nil, 600, 700)[1:],
	} {
		first, second := after(screen(nil, 600, 700), now, "")
		for _, element := range second.Elements {
			if element.Label == "More" && slices.Contains(refs(first.Elements), element.Ref) {
				t.Errorf("%s: %s was kept", name, element.Ref)
			}
		}
	}

	first, second = after(screen(nil, 600, 700), screen(nil, 600, 700), "down")
	renumberedRefs := refs(second.Elements[6:8])
	if slices.Contains(refs(first.Elements), renumberedRefs[0]) || slices.Contains(refs(first.Elements), renumberedRefs[1]) {
		t.Fatalf("identical rows kept their refs through a scroll: %v", renumberedRefs)
	}
}

func TestANewScreenIsPrintedInFullWithNewRefs(t *testing.T) {
	first, second := after(rows(0, "Back", "A", "B", "C", "D"), rows(0, "Back", "W", "X", "Y", "Z"), "")
	if second.Changes != nil {
		t.Fatalf("changes: %+v", second.Changes)
	}
	renumbered(t, first, second, "Back", "W", "X", "Y", "Z")
}

func TestASystemDialogComingOrGoingIsANewScreen(t *testing.T) {
	app := rows(100, "A", "B", "C", "D", "E")
	dialog := append([]Element{row(systemDialogRole, "Allow location?", 0)}, app...)
	other := append([]Element{row(systemDialogRole, "Allow photos?", 0)}, app...)
	for name, screens := range map[string][2][]Element{"appeared": {app, dialog}, "replaced": {dialog, other}, "gone": {dialog, app}} {
		first, second := after(screens[0], screens[1], "")
		if second.Changes != nil {
			t.Errorf("%s: printed as changes: %+v", name, second.Changes)
		}
		renumbered(t, first, second, "A", "B", "C", "D", "E")
		if gone := second.Note == "The system dialog is gone."; gone != (name == "gone") {
			t.Errorf("%s: note %q", name, second.Note)
		}
	}
}

func TestARefIsNeverReused(t *testing.T) {
	e := &Executor{}
	owner := map[string]string{}
	screens := [][]Element{
		rows(0, "A", "B", "C", "D"), rows(0, "B", "C", "D"), rows(0, "A", "B", "C", "D"),
		rows(0, "W", "X", "Y", "Z"), rows(0, "A", "B", "C", "D"), rows(0, "A", "B", "C", "D", "E"),
		nil, rows(0, "A"),
	}
	gone := map[string]bool{}
	for _, screen := range screens {
		result := e.publish(Result{Elements: screen}, e.last(), "")
		now := map[string]bool{}
		for _, element := range result.Elements {
			now[element.Ref] = true
			if gone[element.Ref] {
				t.Fatalf("%s came back as %q", element.Ref, element.Label)
			}
			if was, seen := owner[element.Ref]; seen && was != element.Label {
				t.Fatalf("%s was %q and is now %q", element.Ref, was, element.Label)
			}
			owner[element.Ref] = element.Label
		}
		for ref := range owner {
			if !now[ref] {
				gone[ref] = true
			}
		}
	}
}

// screensBackend answers reads with its current screen and runs act on every action.
type screensBackend struct {
	screen []Element
	act    func() error
}

func (b *screensBackend) Call(_ context.Context, command Command) (Result, error) {
	if command.Op == "snapshot" {
		return Result{Elements: b.screen}, nil
	}
	return Result{Inert: true}, b.act()
}

func (b *screensBackend) Close() error { return nil }

func TestWhichResponsesCarryChanges(t *testing.T) {
	backend := &screensBackend{screen: rows(0, "A", "B", "C", "D"), act: func() error { return nil }}
	e := &Executor{Backend: backend}
	run := func(request Request) Response { return e.Execute(context.Background(), request) }

	if response := run(Request{Op: "see"}); response.Changes != nil {
		t.Fatalf("the first see has changes: %+v", response)
	}
	backend.act = func() error { backend.screen = rows(0, "A", "B", "C", "D", "New"); return nil }
	response := run(Request{Op: "tap", Ref: "e1"})
	if response.Changes == nil || !slices.Equal(response.Changes.Added, []string{"e5"}) || len(response.Elements) != 5 {
		t.Fatalf("tap: %+v", response)
	}
	if response := run(Request{Op: "see"}); response.Changes != nil || response.Elements[4].Ref != "e5" {
		t.Fatalf("see: %+v", response)
	}
	if response := run(Request{Op: "wait", Label: "New", Timeout: DefaultWait}); response.Changes == nil || response.Changes.Unchanged != 5 {
		t.Fatalf("wait: %+v", response)
	}
	if response := run(Request{Op: "wait", Label: "Never", Timeout: 200 * 1e6}); response.Failure == nil || response.Changes != nil || len(response.Elements) != 5 {
		t.Fatalf("a failure with a screen: %+v", response)
	}
	backend.act = func() error { return nil }
	for _, op := range []string{"open", "relaunch"} {
		if response := run(Request{Op: op, App: "app"}); response.Failure != nil || response.Changes != nil {
			t.Fatalf("%s: %+v", op, response)
		}
	}

	ref := run(Request{Op: "see"}).Elements[0].Ref
	backend.act = func() error { return errors.New("connection lost") }
	if response := run(Request{Op: "tap", Ref: ref}); response.Failure == nil || response.Failure.Code != "outcome_unknown" {
		t.Fatalf("outcome: %+v", response)
	}
	if response := run(Request{Op: "tap", Ref: ref}); response.Failure == nil || response.Failure.Code != "stale_ref" {
		t.Fatalf("a ref survived an unknown outcome: %+v", response)
	}
	backend.act = func() error { return nil }
	if response := run(Request{Op: "back"}); response.Changes != nil || slices.Contains(refs(response.Elements), ref) {
		t.Fatalf("the print after an unknown outcome: %+v", response)
	}
}

func TestAFieldKeepsItsRefWhenAButtonComesOrGoesBesideIt(t *testing.T) {
	screen := func(focused bool) []Element {
		elements := rows(200, "A", "B", "C", "D", "E", "F")
		field := row("text-field", "Search", 100)
		if !focused {
			return append([]Element{field}, elements...)
		}
		field.Width = 250
		return append([]Element{field, {Role: "button", Label: "Hide keyboard", X: 255, Y: 100, Width: 45, Height: 40}}, elements...)
	}
	for _, focused := range []bool{true, false} {
		first, second := after(screen(!focused), screen(focused), "")
		kept(t, first, second, "Search", "A", "B", "C", "D", "E", "F")
	}
}

func TestAFieldKeepsItsRefWhenItsPlaceholderLeavesItsLabel(t *testing.T) {
	screen := func(label, value string) []Element {
		field := row("text-view", label, 100)
		field.Value = value
		return append([]Element{field}, rows(200, "A", "B", "C", "D")...)
	}
	for name, test := range map[string]struct {
		empty, filled string
		kept          bool
	}{
		"a label and a placeholder": {"Notes Add a note", "Notes", true},
		"only a placeholder":        {"Add a note", "", true},
		"another field":             {"Notes Add a note", "Comment", false},
		"a longer word":             {"Notes", "Note", false},
	} {
		empty, filled := screen(test.empty, ""), screen(test.filled, "milk")
		for _, screens := range [][2][]Element{{empty, filled}, {filled, empty}} {
			first, second := after(screens[0], screens[1], "")
			if same := second.Elements[0].Ref == first.Elements[0].Ref; same != test.kept {
				t.Errorf("%s: kept its ref: %v, want %v", name, same, test.kept)
			}
		}
	}
	// Two filled fields with different labels are different fields.
	first, second := after(screen("Notes Add a note", "eggs"), screen("Notes", "milk"), "")
	renumbered(t, first, second, "Notes")
}

func TestARecycledRowsFieldIsRenumbered(t *testing.T) {
	screen := func(name string) []Element {
		return append(rows(0, "A", "B", "C", "D", "E", "F"),
			Element{Role: "text", Label: name, X: 0, Y: 800, Width: 200, Height: 40},
			Element{Role: "text-field", Label: "Amount", X: 250, Y: 800, Width: 50, Height: 40})
	}
	first, second := after(screen("Alice"), screen("Bob"), "")
	renumbered(t, first, second, "Amount", "Bob")
}

func TestAnElementKeepsItsRefWhenItsNamesakeGoes(t *testing.T) {
	screen := func(tab bool) []Element {
		elements := rows(100, "A", "B", "C", "D", "E", "F")
		title := []Element{row("other", "Search", 0), row("text", "Account", 0)}
		title[0].Width, title[1].X, title[1].Width = 100, 250, 50
		elements = append(title, elements...)
		if tab {
			elements = append(elements, row("other", "Search", 900))
		}
		return elements
	}
	first, second := after(screen(true), screen(false), "")
	if second.Elements[0].Ref != first.Elements[0].Ref {
		t.Fatalf("the title was renumbered: %+v", second.Elements)
	}
	first, second = after(screen(false), screen(true), "")
	if second.Elements[0].Ref != first.Elements[0].Ref {
		t.Fatalf("the title was renumbered: %+v", second.Elements)
	}
	if ref := second.Elements[len(second.Elements)-1].Ref; slices.Contains(refs(first.Elements), ref) {
		t.Fatalf("the new tab has %s, a ref from the screen before", ref)
	}
}

func TestATextThatChangesInPlaceIsOneChange(t *testing.T) {
	screen := func(label string) []Element {
		return append(rows(0, "A", "B", "C", "D"),
			row("text", "Friends", 300), row("text", "Groups", 350), row("text", "Expenses", 400), row("text", label, 500))
	}
	first, second := after(screen("2 results"), screen("13 results"), "")
	kept(t, first, second, "A", "B", "C", "D")
	if !slices.Equal(second.Changes.Changed, []Change{{Ref: "e8", Label: "2 results"}}) || len(second.Changes.Added)+len(second.Changes.Removed) != 0 {
		t.Fatalf("changes: %+v", second.Changes)
	}
	first, second = after(screen("2 results"), screen("13 results"), "down")
	renumbered(t, first, second, "13 results")
}

func TestATextThatChangesInPlaceIsRenumberedWhenInDoubt(t *testing.T) {
	screen := func(change func(elements []Element) []Element, label string) []Element {
		return change(append(rows(0, "A", "B", "C", "D", "E", "F"), row("text", label, 500)))
	}
	cases := map[string]func([]Element) []Element{
		"a control is under it": func(elements []Element) []Element {
			return append(elements, Element{Role: "other", Blocks: true, X: 0, Y: 490, Width: 300, Height: 60})
		},
		"another text changed too": func(elements []Element) []Element {
			return append(elements, row("text", "also "+elements[6].Label, 600))
		},
		"a control is near it": func(elements []Element) []Element {
			return append(elements, row("button", "Follow", 550))
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			first, second := after(screen(change, "Alice"), screen(change, "Bob"), "")
			renumbered(t, first, second, "Bob")
		})
	}
	moved := func(elements []Element) []Element { return elements }
	now := screen(moved, "Bob")
	now[6].Y = 700
	first, second := after(screen(moved, "Alice"), now, "")
	renumbered(t, first, second, "Bob")
}
