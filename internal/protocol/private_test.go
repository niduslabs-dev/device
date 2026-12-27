package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const madeUp = "plumvault7"

// webPassword is a page as Android reports it, with the real text of the password field in several places.
func webPassword(text string) []Element {
	return []Element{
		{Role: "android.webkit.WebView", Label: "Sign in", Width: 400, Height: 800, Order: 1, End: 20},
		{Role: "android.widget.EditText", Label: "Email", Value: "kiwi@example.test", X: 10, Y: 10, Width: 300, Height: 40, Order: 2, End: 2, Blocks: true},
		{Role: "android.widget.EditText", Label: "Secret", Value: text, X: 10, Y: 100, Width: 300, Height: 40, Order: 3, End: 5, Blocks: true, Secret: true},
		{Role: "android.view.View", Label: text, X: 12, Y: 102, Width: 100, Height: 30, Order: 4, End: 4},
		{Role: "android.widget.Button", Label: "Show", X: 250, Y: 105, Width: 50, Height: 30, Order: 5, End: 5, Blocks: true},
		{Role: "android.widget.Button", Label: "Go", X: 10, Y: 200, Width: 100, Height: 40, Order: 6, End: 6, Blocks: true},
		{Role: "android.widget.Button", Label: "Go", X: 10, Y: 100, Width: 390, Height: 40, Order: 2, End: 2, Blocks: true},
	}
}

func elementNamed(elements []Element, label string) Element {
	for _, element := range elements {
		if element.Label == label {
			return element
		}
	}
	return Element{}
}

func TestHidePrivate(t *testing.T) {
	raw := webPassword(madeUp)
	got := hidePrivate(raw)
	if raw[2].Value != madeUp {
		t.Fatal("the backend's own screen was changed")
	}
	if got[2].Value != strings.Repeat("•", len(madeUp)) || got[2].Label != "Secret" || got[2].Hidden != madeUp {
		t.Errorf("field: %+v", got[2])
	}
	if got[3].Label != "" || got[4].Label != "Show" || got[1].Value != "kiwi@example.test" {
		t.Errorf("others: %+v", got)
	}
	if empty := hidePrivate(webPassword("")); empty[2].Value != "" {
		t.Errorf("an empty field reads as filled: %+v", empty[2])
	}
	if native := hidePrivate(webPassword("••••")); native[2].Value != "••••" || native[2].Label != "Secret" {
		t.Errorf("native: %+v", native)
	}
	field := Element{Role: "secure-text-field", Label: "PIN", Value: "4821", X: 0, Y: 0, Width: 200, Height: 40, Order: 1, End: 2}
	for name, test := range map[string]struct {
		element Element
		want    string
	}{
		"its text below it":      {Element{Role: "text", Label: "4821", X: 500, Width: 9, Height: 9, Order: 2, End: 2}, ""},
		"another name below it":  {Element{Role: "text", Label: "Your PIN", Width: 9, Height: 9, Order: 2, End: 2}, "Your PIN"},
		"its own label below it": {Element{Role: "text", Label: "PIN", Width: 9, Height: 9, Order: 2, End: 2}, "PIN"},
		"one digit over it":      {Element{Role: "text", Label: "8", Width: 9, Height: 9, Order: 5, End: 5}, ""},
		"a hint over it":         {Element{Role: "text", Label: "Enter it", Width: 9, Height: 9, Order: 5, End: 5}, "Enter it"},
		"a button that says it":  {Element{Role: "button", Label: "Clear 4821", Width: 9, Height: 9, Order: 2, End: 2, Blocks: true}, ""},
		"text elsewhere":         {Element{Role: "text", Label: "Room 4821", Y: 300, Width: 9, Height: 9, Order: 5, End: 5}, "Room 4821"},
	} {
		if got := hidePrivate([]Element{field, test.element})[1].Label; got != test.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	suggested := hidePrivate([]Element{field, {Role: keyboardRole, Y: 500, Width: 400, Height: 300, Order: 7, End: 9}, {Role: "button", Label: "4821", Y: 500, Width: 90, Height: 30, Order: 8, End: 8}})
	if suggested[2].Label != "" {
		t.Errorf("suggestion: %+v", suggested[2])
	}
	dialog := hidePrivate([]Element{{Role: systemDialogRole, Label: "4821"}, field, {Role: "text", Label: "4821", Width: 9, Height: 9, Order: 2, End: 2}})
	if dialog[0].Label != "System dialog" {
		t.Errorf("dialog: %+v", dialog[0])
	}
	repeated := field
	repeated.Label = "PIN 4821"
	if got := hidePrivate([]Element{repeated})[0].Label; got != "" {
		t.Errorf("the field's own label: %q", got)
	}
}

// privateApp shows a web page whose password field changes with every action.
type privateApp struct {
	texts []string
	acted int
	open  bool
}

func (a *privateApp) Call(_ context.Context, command Command) (Result, error) {
	switch command.Op {
	case "snapshot":
	case "logs", "perf", "screenshot", "record-start", "record-stop", "react", "install":
		return Result{Elements: webPassword(a.texts[0])}, nil
	default:
		a.acted++
	}
	screen := webPassword(a.texts[a.acted%len(a.texts)])
	screen[2].Secret = !a.open || a.acted%2 == 1
	return Result{Elements: screen, FrameUnit: "px", App: "a.test"}, nil
}

func (*privateApp) Close() error { return nil }

func assertHidden(t *testing.T, name string, response Response, words ...string) {
	t.Helper()
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range words {
		if strings.Contains(string(data), word) || strings.Contains(fmt.Sprintf("%+v", response), word) {
			t.Errorf("%s shows %q: %s", name, word, data)
		}
	}
}

func TestPrivateTextInNoAnswer(t *testing.T) {
	const second = "figcellar"
	short := 700 * time.Millisecond
	step := func(line int, request Request) FlowStep { return FlowStep{Line: line, Request: request} }
	for name, make := range map[string]func(field string) Request{
		"see":            func(string) Request { return Request{Op: "see"} },
		"type":           func(field string) Request { return Request{Op: "type", Ref: field, Text: second} },
		"type expect":    func(field string) Request { return Request{Op: "type", Ref: field, Text: second, Expect: "Email"} },
		"tap":            func(field string) Request { return Request{Op: "tap", Ref: field} },
		"hold":           func(field string) Request { return Request{Op: "hold", Ref: field} },
		"taps":           func(field string) Request { return Request{Op: "taps", Targets: []string{field}, Gap: DefaultGap} },
		"scroll":         func(string) Request { return Request{Op: "scroll", Direction: "down"} },
		"swipe":          func(field string) Request { return Request{Op: "swipe", Direction: "left", Ref: field} },
		"back":           func(string) Request { return Request{Op: "back"} },
		"home":           func(string) Request { return Request{Op: "home"} },
		"hide-keyboard":  func(string) Request { return Request{Op: "hide-keyboard"} },
		"open":           func(string) Request { return Request{Op: "open", App: "a.test"} },
		"relaunch":       func(string) Request { return Request{Op: "relaunch", App: "a.test"} },
		"logs":           func(string) Request { return Request{Op: "logs", Last: time.Minute} },
		"perf":           func(string) Request { return Request{Op: "perf"} },
		"shot":           func(string) Request { return Request{Op: "shot", Path: "/a.png"} },
		"wait":           func(string) Request { return Request{Op: "wait", Label: "Nothing", Timeout: short} },
		"wait contains":  func(string) Request { return Request{Op: "wait", Label: "vault", Contains: true, Timeout: short} },
		"wait value":     func(string) Request { return Request{Op: "wait", Label: "Secret", HasValue: "guess", Timeout: short} },
		"wait gone":      func(string) Request { return Request{Op: "wait", Label: "Secret", Gone: true, Timeout: short} },
		"covered target": func(string) Request { return Request{Op: "tap", Ref: "e999"} },
		"flow": func(string) Request {
			return Request{Op: "run", Steps: []FlowStep{step(1, Request{Op: "type", Label: "Secret", Text: second}), step(2, Request{Op: "wait", Label: "Secret", HasValue: "guess", Timeout: short})}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app := &privateApp{texts: []string{madeUp, second}}
			executor := &Executor{Backend: app, Observe: true}
			first := executor.Execute(t.Context(), Request{Op: "see"})
			assertHidden(t, "see", first, madeUp, second)
			field := elementNamed(first.Elements, "Secret").Ref
			if field == "" {
				t.Fatalf("no field: %+v", first)
			}
			assertHidden(t, name, executor.Execute(t.Context(), make(field)), madeUp, second)
			assertHidden(t, name+", then see", executor.Execute(t.Context(), Request{Op: "see"}), madeUp, second)
		})
	}
}

func TestPrivateTextThatIsALabel(t *testing.T) {
	custom := Element{Role: "android.widget.TextView", Label: madeUp, Width: 300, Height: 40, Secret: true}
	response := (&Executor{Backend: &reads{screens: []Result{{Elements: []Element{custom}}}}}).Execute(t.Context(), Request{Op: "see"})
	assertHidden(t, "see", response, madeUp)
	if len(response.Elements) != 1 || response.Elements[0].Label != strings.Repeat("•", len(madeUp)) {
		t.Errorf("got %+v", response)
	}
}

func TestPrivateLengthShowsTyping(t *testing.T) {
	executor := &Executor{Backend: &privateApp{texts: []string{madeUp, "fig"}}}
	first := executor.Execute(t.Context(), Request{Op: "see"})
	response := executor.Execute(t.Context(), Request{Op: "type", Ref: elementNamed(first.Elements, "Secret").Ref, Text: "fig"})
	if response.Changes == nil || len(response.Changes.Changed) != 1 || response.Changes.Changed[0].Value != strings.Repeat("•", len(madeUp)) {
		t.Fatalf("got %+v", response)
	}
	if now := elementNamed(response.Elements, "Secret"); now.Value != "•••" {
		t.Errorf("now %+v", now)
	}
}

func TestFieldThatBecomesPrivateHidesItsOldText(t *testing.T) {
	old := []Element{{Ref: "e1", Role: "text-field", Label: "Secret", Value: madeUp, Width: 300, Height: 40}}
	now := []Element{{Ref: "e1", Role: "text-field", Label: "Secret", Value: "•••", Width: 300, Height: 40, Secret: true}}
	if changes := changesBetween(old, now, []int{0}); changes.Changed[0].Value != strings.Repeat("•", len(madeUp)) {
		t.Errorf("changed: %+v", changes)
	}
	now[0].Value = strings.Repeat("•", len(madeUp))
	if changes := changesBetween(old, now, []int{0}); len(changes.Changed) != 1 || changes.Changed[0].Value != now[0].Value {
		t.Errorf("the same text, hidden since, counts as unchanged: %+v", changes)
	}
	now[0].Ref = "e2"
	if changes := changesBetween(old, now, []int{-1}); strings.Contains(changes.Removed[0].Value, madeUp) {
		t.Errorf("removed: %+v", changes)
	}
}

// TestOnlyOneWayToTheBackend fails when a new path reads the screen without hiding private fields.
func TestOnlyOneWayToTheBackend(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "private.go" {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), "Backend.Call(") {
			t.Errorf("%s calls the backend itself: use Executor.call, which hides private text", file)
		}
	}
}
