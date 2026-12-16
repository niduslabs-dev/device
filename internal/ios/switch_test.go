package ios

import (
	"slices"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestMergeSwitches(t *testing.T) {
	row := protocol.Element{Role: "switch", Label: "Sound", ID: "sound", Value: "1", X: 36, Y: 480, Width: 330, Height: 29, Order: 2, End: 5, Blocks: true}
	control := protocol.Element{Role: "switch", Value: "1", X: 305, Y: 481, Width: 63, Height: 29, Order: 4, End: 4, Blocks: true}
	after := protocol.Element{Role: "button", Label: "Next", Order: 6, End: 6, Blocks: true}
	merged := row
	merged.X, merged.Y, merged.Width, merged.Height = 305, 481, 63, 29
	caption := protocol.Element{Role: "text", Label: "Plays a click", Order: 3, End: 3}
	with := func(element protocol.Element, change func(*protocol.Element)) protocol.Element {
		change(&element)
		return element
	}
	other := with(control, func(e *protocol.Element) { e.X, e.Order, e.End = 200, 5, 5 })
	info := protocol.Element{Role: "button", Label: "More info", Order: 5, End: 5, Blocks: true}
	nested := with(control, func(e *protocol.Element) { e.X, e.Order, e.End = 310, 5, 5 })
	wide := with(control, func(e *protocol.Element) { e.End = 5 })
	for _, test := range []struct {
		name     string
		in, want []protocol.Element
	}{
		{"row and control", []protocol.Element{row, control, after}, []protocol.Element{merged, after}},
		{"text inside is kept", []protocol.Element{row, caption, control}, []protocol.Element{merged, caption}},
		{"the innermost of a chain", []protocol.Element{row, wide, nested}, []protocol.Element{with(merged, func(e *protocol.Element) { e.X = 310 })}},
		{"the row's label as a button", []protocol.Element{row, {Role: "button", Label: "Sound", ID: "sound", Order: 3, End: 3, Blocks: true}, control}, []protocol.Element{merged}},
		{"a longer row label", []protocol.Element{with(row, func(e *protocol.Element) { e.Label = "Sound, Key sounds" }), {Role: "button", Label: "Sound", ID: "sound", Order: 3, End: 3, Blocks: true}, control}, []protocol.Element{with(merged, func(e *protocol.Element) { e.Label = "Sound, Key sounds" })}},
		{"a switch on its own", []protocol.Element{row, after}, []protocol.Element{row, after}},
		{"two switches in a row", []protocol.Element{row, control, other}, []protocol.Element{row, control, other}},
		{"a button beside the control", []protocol.Element{row, control, info}, []protocol.Element{row, control, info}},
		{"a control with another label", []protocol.Element{row, with(control, func(e *protocol.Element) { e.Label = "Key sounds" })}, []protocol.Element{merged}},
		{"a control in another state", []protocol.Element{row, with(control, func(e *protocol.Element) { e.Value = "0" })}, []protocol.Element{row, with(control, func(e *protocol.Element) { e.Value = "0" })}},
		{"a switch after, not inside", []protocol.Element{with(row, func(e *protocol.Element) { e.End = 3 }), control}, []protocol.Element{with(row, func(e *protocol.Element) { e.End = 3 }), control}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := mergeSwitches(test.in); !slices.Equal(got, test.want) {
				t.Fatalf("got  %+v\nwant %+v", got, test.want)
			}
		})
	}
}
