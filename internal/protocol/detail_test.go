package protocol

import "testing"

func TestIdenticalRowsGetTheTextThatTellsThemApart(t *testing.T) {
	row := func(y int, label, name, amount string) []Element {
		return []Element{
			{Role: "button", Label: label, X: 0, Y: y, Width: 260, Height: 44},
			{Role: "text", Label: name, X: 100, Y: y + 12, Width: 60, Height: 20},
			{Role: "text", Label: amount, X: 270, Y: y + 12, Width: 60, Height: 20},
		}
	}
	var raw []Element
	raw = append(raw, row(100, "Open Coffee", "Coffee", "$4.50")...)
	raw = append(raw, row(144, "Open Coffee", "Coffee", "$7.25")...)
	raw = append(raw, row(188, "Open Lunch", "Lunch", "$12.00")...)
	published := (&Executor{}).publish(Result{Elements: raw}, printed{}, "").Elements
	got := map[string]string{}
	for _, element := range published {
		if element.Role == "button" {
			got[element.Ref] = element.Detail
		} else if element.Detail != "" && element.Label != "Coffee" {
			t.Fatalf("%+v got a detail", element)
		}
	}
	want := map[string]string{"e1": "$4.50", "e4": "$7.25", "e7": ""}
	for ref, detail := range want {
		if got[ref] != detail {
			t.Fatalf("%s detail = %q, want %q (all: %v)", ref, got[ref], detail, got)
		}
	}
}

func TestIdenticalLinesWithNothingToTellThemApartStayAsTheyAre(t *testing.T) {
	raw := []Element{
		{Role: "button", Label: "Delete", X: 0, Y: 0, Width: 100, Height: 40},
		{Role: "button", Label: "Delete", X: 0, Y: 100, Width: 100, Height: 40},
	}
	for _, element := range (&Executor{}).publish(Result{Elements: raw}, printed{}, "").Elements {
		if element.Detail != "" {
			t.Fatalf("%+v got a detail", element)
		}
	}
}

func TestAUniqueLineGetsNoDetail(t *testing.T) {
	raw := []Element{
		{Role: "button", Label: "Coffee", X: 0, Y: 0, Width: 200, Height: 40},
		{Role: "text", Label: "$4.50", X: 220, Y: 10, Width: 60, Height: 20},
	}
	if detail := (&Executor{}).publish(Result{Elements: raw}, printed{}, "").Elements[0].Detail; detail != "" {
		t.Fatalf("detail = %q", detail)
	}
}
