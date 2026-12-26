package protocol

import (
	"context"
	"strings"
	"testing"
)

func TestTapsOnCoveredElements(t *testing.T) {
	row := Element{Label: "Open Petrol", Role: "button", Blocks: true, Order: 2, End: 4, X: 0, Y: 100, Width: 400, Height: 60}
	text := Element{Label: "Petrol", Role: "text", Order: 3, End: 3, X: 20, Y: 110, Width: 100, Height: 20}
	toggle := Element{Label: "Pin", Role: "switch", Blocks: true, Order: 4, End: 4, X: 340, Y: 110, Width: 50, Height: 40}
	add := func(x, y, width, height int) Element {
		return Element{Label: "Add expense", Role: "button", Blocks: true, Order: 9, End: 9, X: x, Y: y, Width: width, Height: height}
	}
	behind := Element{Role: "other", Label: "Backdrop", Blocks: true, Order: 1, End: 1, Width: 400, Height: 800}
	keyboard := Element{Role: "keyboard", Order: 10, End: 12, Y: 500, Width: 400, Height: 300}
	key := Element{Label: "a", Role: "other", Blocks: true, Order: 11, End: 11, X: 10, Y: 520, Width: 40, Height: 50}
	tab := Element{Label: "Friends", Role: "button", Blocks: true, Order: 5, End: 5, X: 10, Y: 720, Width: 90, Height: 50}
	screen := func(extra ...Element) []Element {
		return append([]Element{behind, row, text, toggle}, extra...)
	}
	tests := []struct {
		name    string
		screen  []Element
		target  Element
		refused string
		moved   bool
	}{
		{name: "nothing on top", screen: screen(), target: row},
		{name: "a label inside its button", screen: screen(), target: text},
		{name: "a control inside a row", screen: screen(), target: toggle},
		{name: "a clickable view behind plain text", screen: []Element{behind, {Label: "Title", Order: 5, End: 5, X: 50, Y: 400, Width: 100, Height: 30}}, target: Element{Label: "Title", Order: 5, End: 5, X: 50, Y: 400, Width: 100, Height: 30}},
		{name: "the same control listed twice", screen: screen(add(0, 100, 400, 60)), target: row},
		{name: "middle covered, the rest clear", screen: screen(add(150, 110, 100, 40)), target: row, moved: true},
		{name: "only a sliver clear", screen: screen(add(0, 108, 400, 60)), target: row, refused: `under button "Add expense"`},
		{name: "wholly covered", screen: screen(add(0, 90, 400, 100)), target: row, refused: `under button "Add expense"`},
		{name: "a label under another view", screen: screen(add(0, 90, 400, 100)), target: text, refused: `under button "Add expense"`},
		{name: "under the keyboard", screen: screen(keyboard, key, tab), target: tab, refused: "under the keyboard"},
		{name: "a key on the keyboard", screen: screen(keyboard, key, tab), target: key},
		{name: "a key drawn outside the keyboard's tree", screen: screen(keyboard, key, tab), target: Element{Label: "Emoji", Role: "button", Blocks: true, Order: 15, End: 15, X: 10, Y: 740, Width: 60, Height: 60}},
		{name: "above the keyboard", screen: screen(keyboard, key, tab), target: row},
		{name: "a backend without tree places", screen: screen(add(0, 90, 400, 100)), target: Element{Label: "Plain", X: 0, Y: 100, Width: 400, Height: 60}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sent := 0
			var tapped Command
			e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
				if command.Op != "snapshot" {
					sent++
					tapped = command
					return Result{Inert: true}, nil
				}
				return Result{Elements: test.screen}, nil
			}}}
			e.screen = Result{Elements: test.screen}
			target := test.target
			target.Ref = "e1"
			e.published = []Element{target}
			for _, op := range []string{"tap", "type"} {
				sent = 0
				e.screen, e.published = Result{Elements: test.screen, FrameUnit: "point"}, []Element{target}
				response := e.Execute(context.Background(), Request{Op: op, Ref: "e1"})
				if test.refused != "" {
					if sent != 0 || response.Failure == nil || response.Failure.Code != "not_sent" || !strings.Contains(response.Failure.Message, test.refused) {
						t.Fatalf("%s: sent %d, %+v", op, sent, response.Failure)
					}
					continue
				}
				if sent != 1 || response.Failure != nil {
					t.Fatalf("%s: sent %d, %+v", op, sent, response.Failure)
				}
				center := tapped.X == target.X+target.Width/2 && tapped.Y == target.Y+target.Height/2
				if center == test.moved || !target.containsPoint(tapped.X, tapped.Y) {
					t.Fatalf("%s at %d,%d", op, tapped.X, tapped.Y)
				}
			}
		})
	}
}

func TestPublishedElementsHideTreePlaces(t *testing.T) {
	e := &Executor{}
	shown := e.publish(Result{Elements: []Element{{Label: "A", Role: "button", Blocks: true, Order: 2, End: 3, Width: 10, Height: 10}}}, printed{}, "")
	if element := shown.Elements[0]; element.Order != 0 || element.End != 0 || element.Blocks {
		t.Fatalf("%+v", element)
	}
}

func TestTapsOnElementsCutByAList(t *testing.T) {
	send := Element{Label: "Send", Role: "button", Blocks: true, Order: 1, End: 1, Y: 180, Width: 400, Height: 60}
	pay := Element{Label: "Pay", Role: "button", Blocks: true, Order: 9, End: 9, Y: 570, Width: 400, Height: 60}
	follow := func(x, y int, seen Seen) Element {
		return Element{Label: "Follow", Role: "button", Blocks: true, Order: 4, End: 4, X: x, Y: y, Width: 100, Height: 60, Seen: seen}
	}
	whole := func(cut string) Seen { return Seen{Cut: cut} }
	tests := []struct {
		name    string
		target  Element
		x, y    int
		refused string
	}{
		{name: "whole", target: follow(280, 300, Seen{}), x: 330, y: 330},
		{name: "cut at the top", target: follow(280, 200, Seen{X: 280, Y: 240, Width: 100, Height: 20, Cut: "top"}), x: 330, y: 256},
		{name: "a sliver at the top", target: follow(280, 190, Seen{X: 280, Y: 240, Width: 100, Height: 10, Cut: "top"}), refused: "scroll up"},
		{name: "cut at the bottom, under a button drawn later", target: follow(280, 540, Seen{X: 280, Y: 540, Width: 100, Height: 30, Cut: "bottom"}), x: 330, y: 549},
		{name: "a sliver at the bottom", target: follow(280, 560, Seen{X: 280, Y: 560, Width: 100, Height: 10, Cut: "bottom"}), refused: "scroll down"},
		{name: "taller than its list", target: follow(280, 300, Seen{X: 280, Y: 310, Width: 100, Height: 16, Cut: "top,bottom"}), x: 330, y: 318},
		{name: "cut at the side", target: follow(280, 300, Seen{X: 280, Y: 300, Width: 40, Height: 60, Cut: "right"}), x: 294, y: 330},
		{name: "wholly above", target: follow(280, 180, whole("top")), refused: "scroll up"},
		{name: "wholly past the right", target: follow(280, 300, whole("right")), refused: "swipe left"},
		{name: "a button beside the list, over which a hidden row lies", target: send, x: 200, y: 210},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			screen := []Element{send, pay}
			if test.target.Label == "Send" {
				screen = append(screen, follow(150, 190, whole("top")))
			} else {
				screen = append(screen, test.target)
			}
			sent := Command{}
			e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
				if command.Op != "snapshot" {
					sent = command
					return Result{Inert: true}, nil
				}
				return Result{Elements: screen, FrameUnit: "point"}, nil
			}}, screen: Result{Elements: screen, FrameUnit: "point"}}
			target := test.target
			target.Ref = "e1"
			e.published = []Element{target}
			response := e.Execute(context.Background(), Request{Op: "tap", Ref: "e1"})
			if test.refused != "" {
				if sent.Op != "" || response.Failure == nil || response.Failure.Code != "not_sent" || !strings.Contains(response.Failure.Message, test.refused) {
					t.Fatalf("sent %+v, response %+v", sent, response.Failure)
				}
				return
			}
			if response.Failure != nil || sent.X != test.x || sent.Y != test.y {
				t.Fatalf("sent %d,%d, want %d,%d: %+v", sent.X, sent.Y, test.x, test.y, response.Failure)
			}
		})
	}
}

func TestSwipesOnARowCutByItsListStartOnThePartThatShows(t *testing.T) {
	row := Element{Label: "Row", Role: "cell", Blocks: true, Order: 2, End: 2, Y: 200, Width: 400, Height: 60, Seen: Seen{Y: 240, Width: 400, Height: 20, Cut: "top"}}
	from, to, _, ok := swipePath([]Element{row}, row, "left", 12)
	if !ok || from != (point{340, 256}) || to != (point{60, 256}) {
		t.Fatalf("from %v to %v, %v", from, to, ok)
	}
	from, _, _, clear, room := verticalSwipePath(Result{Elements: []Element{row}, FrameUnit: "point", Height: 800}, row, "down", 800)
	if !clear || !room || from.y < 252 {
		t.Fatalf("from %v, clear %v, room %v", from, clear, room)
	}
}

func TestARowThatIsCutByItsListKeepsItsRef(t *testing.T) {
	screen := func(offset int) Result {
		var elements []Element
		for index, name := range []string{"Asha", "Bela", "Chand", "Dev"} {
			row := Element{Label: name, Role: "button", Blocks: true, Order: index + 1, End: index + 1, Y: 240 + index*60 - offset, Width: 400, Height: 60}
			if row.Y < 240 {
				row.Seen = Seen{Y: 240, Width: 400, Height: row.Y + 60 - 240, Cut: "top"}
			}
			elements = append(elements, row)
		}
		return Result{Elements: elements, FrameUnit: "point"}
	}
	e := &Executor{}
	before := e.publish(screen(0), printed{}, "")
	after := e.publish(screen(30), e.last(), "down")
	if after.Changes == nil || after.Changes.Unchanged != 4 || after.Elements[0].Ref != before.Elements[0].Ref {
		t.Fatalf("the cut row lost its ref: %+v", after)
	}
	if first := after.Elements[0]; first.Y != 240 || first.Height != 30 || first.Seen != (Seen{}) {
		t.Fatalf("printed with frame %+v", first)
	}
}
