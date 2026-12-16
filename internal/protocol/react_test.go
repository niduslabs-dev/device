package protocol

import (
	"strings"
	"testing"
)

func TestComponentLines(t *testing.T) {
	components := []Component{
		{Name: "App"},
		{Depth: 1, Name: "Row", Key: "a", Props: map[string]any{"title": "<b>"}, State: []any{true, 2.0}},
	}
	want := "App\n Row  key=\"a\"  {\"title\":\"<b>\"}  state=[true,2]\n(3 more components left out. Add or narrow a filter.)\n"
	if got := ComponentLines(components, 3, false); got != want {
		t.Fatalf("got %q", got)
	}
	long := []Component{{Name: "Text", Props: map[string]any{"text": strings.Repeat("x", 5000)}}}
	if short, wide := ComponentLines(long, 0, false), ComponentLines(long, 0, true); len(short) > maxTreeLine+5 || len(wide) <= len(short) {
		t.Fatalf("lines of %d and %d bytes", len(short), len(wide))
	}
}
