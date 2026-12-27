package protocol

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func typeBeside(label, beside string) Request {
	return Request{Op: "type", Label: label, Text: "250", Beside: beside}
}

func tapBeside(label, beside string) Request {
	return Request{Op: "tap", Label: label, Beside: beside}
}

// boxRow is a name with a second line under it and a box to its right, as in Splito's split sheet.
func boxRow(name, id string, y int) []Element {
	return []Element{
		{Role: "text", Label: name, X: 20, Y: y, Width: 100, Height: 20},
		{Role: "text", Label: "₹0.00", X: 20, Y: y + 20, Width: 100, Height: 16},
		{Role: "text", Label: "₹", X: 200, Y: y + 5, Width: 10, Height: 30},
		{Role: "text-field", Label: "0", ID: id, X: 220, Y: y, Width: 100, Height: 40, Blocks: true},
	}
}

func stacked(all ...[]Element) []Element { return place(slices.Concat(all...)...) }

// refusal is what a step says at the end of its time when the screen has no target for it.
func refusal(t *testing.T, request Request, elements []Element) string {
	t.Helper()
	screen := Result{FrameUnit: "point", Elements: elements}
	executor := &Executor{Backend: funcBackend(func(Command) (Result, error) { return screen, nil })}
	f := &flowRun{Executor: executor, ctx: t.Context(), stop: t.Context()}
	if _, ok := f.targets(screen, request, []string{request.Label}); ok {
		t.Fatalf("%+v found a target", request)
	}
	return f.notFound(request, []string{request.Label}, sight{screen: screen, read: true}).Failure.Message
}

func TestBesidePicksTheRow(t *testing.T) {
	t.Parallel()
	for name, screen := range map[string][]Element{
		"two rows":   stacked(boxRow("Jatin", "jatin", 100), boxRow("Vikram\u00a0 Rao", "vikram", 160)),
		"three rows": stacked(boxRow("Jatin", "jatin", 100), boxRow("Vikram Rao", "vikram", 160), boxRow("Vikram", "other", 220)),
		"one left":   stacked(boxRow("Vikram Rao", "vikram", 160)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &flowApp{screen: screen}
			mustWork(t, play(t, s, typeBeside("0", "Vikram Rao"), tapBeside("0", " Vikram  Rao"), Request{Op: "hold", Label: "0", Beside: "Vikram Rao"}))
			mustLog(t, s, "fill vikram", "tap vikram", "hold vikram")
		})
	}
}

func TestBesideRefuses(t *testing.T) {
	t.Parallel()
	jatin, vikram, sohail := boxRow("Jatin", "", 100), boxRow("Vikram", "", 160), boxRow("Sohail", "", 220)
	for name, test := range map[string]struct {
		request Request
		screen  []Element
		want    string
	}{
		"the other one is gone":  {typeBeside("0", "Vikram"), stacked(jatin), `no control labelled "0" has "Vikram" beside it, so nothing was sent. On the screen: "0" (beside "Jatin", "₹0.00", "₹").`},
		"text on another row":    {typeBeside("0", "Total"), stacked(jatin, vikram, []Element{at("text", "Total", "", 300)}), `On the screen: "0" (beside "Jatin") and "0" (beside "Vikram").`},
		"part of the text":       {typeBeside("0", "Vik"), stacked(jatin, vikram), `has "Vik" beside it`},
		"other case":             {typeBeside("0", "vikram"), stacked(jatin, vikram), `has "vikram" beside it`},
		"equal text":             {typeBeside("0", "₹"), stacked(jatin, vikram, sohail), `3 controls labelled "0" have "₹" beside them, so nothing was sent: "0" (beside "Jatin"), "0" (beside "Vikram") and "0" (beside "Sohail").`},
		"equal rows":             {typeBeside("0", "Vikram"), stacked(vikram, boxRow("Vikram", "", 220)), `2 controls labelled "0" have "Vikram" beside them`},
		"side by side":           {tapBeside("Edit", "Jatin"), place(at("text", "Jatin", "", 100), Element{Role: "button", Label: "Edit", X: 130, Y: 100, Width: 50, Height: 40, Blocks: true}, Element{Role: "button", Label: "Edit", X: 300, Y: 100, Width: 50, Height: 40, Blocks: true}), `2 controls labelled "Edit"`},
		"no such label":          {typeBeside("5", "Vikram"), stacked(jatin, vikram), `"5" did not appear`},
		"nothing beside":         {tapBeside("Edit", "Vikram"), place(button("Edit", "", 100)), `"Edit" (nothing beside it)`},
		"without it":             {Request{Op: "type", Label: "0", Text: "250"}, stacked(jatin, vikram), `"0" is the label of 2 controls, so nothing was sent: "0" (beside "Jatin") and "0" (beside "Vikram"). To pick one, add --beside`},
		"without it, contains":   {tapWith("0"), stacked(jatin, vikram), `"0" is in the labels of 2 controls, so nothing was sent: "0" (beside "Jatin") and "0" (beside "Vikram"). To pick one, add --beside`},
		"nothing tells":          {tap("Edit"), place(button("Edit", "", 100), button("Edit", "", 200)), `"Edit" is the label of 2 controls, so nothing was sent.`},
		"cut off":                {tapBeside("0", "Vikram"), stacked(jatin, cutOff(vikram)), `"0" is cut off by the list it is in`},
		"contains, wrong beside": {Request{Op: "tap", Label: "0", Contains: true, Beside: "Total"}, stacked(jatin), `no control with "0" in its label has "Total" beside it`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			message := refusal(t, test.request, test.screen)
			if !strings.Contains(message, test.want) || strings.Contains(message, "250") {
				t.Errorf("got  %s\nwant %s", message, test.want)
			}
			if name == "nothing tells" && strings.Contains(message, "--beside") {
				t.Error(message)
			}
		})
	}
}

func cutOff(row []Element) []Element {
	row = slices.Clone(row)
	box := &row[len(row)-1]
	box.Seen = Seen{X: box.X, Y: box.Y + 38, Width: box.Width, Height: 2, Cut: "top"}
	return row
}

func TestBesideWithContains(t *testing.T) {
	t.Parallel()
	row := func(label, group, id string, y int) []Element {
		return []Element{{Role: "text", Label: group, X: 200, Y: y, Width: 100, Height: 40}, button(label, id, y)}
	}
	s := &flowApp{screen: stacked(row("Krrish, pays you ₹5", "Goa", "goa", 100), row("Krrish, pays you ₹9", "Home", "home", 160), row("Rudy", "Home", "rudy", 220))}
	mustWork(t, play(t, s, Request{Op: "tap", Label: "Krrish", Contains: true, Beside: "Home"}, Request{Op: "hold", Label: "Krrish", Contains: true, Beside: "Goa"}))
	mustLog(t, s, "tap home", "hold goa")
}

// The box moves to another person while the list is still loading, and a covered box is never typed into.
func TestBesideWaitsForTheRowToHoldStill(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: stacked(boxRow("Vikram", "old", 100))}
	s.later(60*time.Millisecond, stacked(boxRow("Jatin", "jatin", 100), boxRow("Vikram", "vikram", 160))...)
	mustWork(t, play(t, s, typeBeside("0", "Vikram")))
	mustLog(t, s, "fill vikram")

	covered := stacked(boxRow("Vikram", "vikram", 160), []Element{{Role: "button", Label: "Sheet", Width: 400, Height: 700, Blocks: true}})
	if message := refusal(t, typeBeside("0", "Vikram"), covered); !strings.Contains(message, "Sheet") {
		t.Error(message)
	}
}

// Another text that slides through the row of a box that stays must not lend it its name.
func TestBesideNeedsTheTextToHoldStill(t *testing.T) {
	t.Parallel()
	box := Element{Role: "text-field", Label: "0", ID: "jatin", X: 220, Y: 100, Width: 100, Height: 40, Blocks: true}
	sliding := func(y int) []Element { return place(box, at("text", "Vikram", "", y)) }
	s := &flowApp{screen: sliding(80)}
	for step := range 20 {
		s.later(time.Duration(100*(step+1))*time.Millisecond, sliding(81+step)...)
	}
	s.later(2100*time.Millisecond, place(box, at("text", "Vikram", "", 300))...)
	mustFail(t, play(t, s, typeBeside("0", "Vikram")), "not_sent", `no control labelled "0" has "Vikram" beside it`)
	mustLog(t, s)
}

// Android lists the screen behind a sheet too. A name there that is level with a box isn't beside it.
func TestBesideLeavesOutTheScreenBehind(t *testing.T) {
	t.Parallel()
	behind := []Element{{Role: "text", Label: "Vikram", X: 20, Y: 105, Width: 100, Height: 20}, {Role: "text", Label: "owes you", X: 300, Y: 160, Width: 60, Height: 20}}
	sheet := Element{Role: "other", Width: 400, Height: 800, Blocks: true}
	screen := func(rows ...[]Element) []Element {
		all := stacked(append([][]Element{behind, {sheet}}, rows...)...)
		all[len(behind)].End = len(all)
		return all
	}
	both := screen(boxRow("Jatin", "jatin", 100), boxRow("Vikram", "vikram", 160))
	s := &flowApp{screen: both}
	mustWork(t, play(t, s, typeBeside("0", "Vikram")))
	mustLog(t, s, "fill vikram")
	if message := refusal(t, typeBeside("0", "Vikram"), screen(boxRow("Jatin", "", 100))); !strings.Contains(message, `"0" (beside "Jatin", "₹0.00", "₹")`) {
		t.Error(message)
	}

	executor := &Executor{}
	var details []string
	for _, element := range executor.publish(Result{Elements: both}, printed{}, "").Elements {
		if element.Label == "0" {
			details = append(details, element.Detail)
		}
	}
	if !slices.Equal(details, []string{"Jatin", "Vikram"}) {
		t.Errorf("the boxes are printed with %q", details)
	}
}

// The number pad has a 0 too, which is beside nothing.
func TestBesideNeverMeansAKey(t *testing.T) {
	t.Parallel()
	key := Element{Role: "button", Label: "0", ID: "key", X: 150, Y: 740, Width: 90, Height: 40, Blocks: true}
	keyboard := Element{Role: keyboardRole, Y: 500, Width: 400, Height: 300}
	screen := stacked(boxRow("Vikram", "vikram", 100), []Element{keyboard, key})
	keyboardAt := len(screen) - 2
	screen[keyboardAt].End = screen[keyboardAt].Order + 1
	s := &flowApp{screen: screen}
	mustWork(t, play(t, s, tapBeside("0", "Vikram")))
	mustLog(t, s, "tap vikram")

	reads := 0
	backend := keyedBackend{reads: &reads, keyboard: Keyboard{Editable: true, Keys: []Element{{Role: "key", Label: "0", Y: 1250, Width: 100, Height: 50, Blocks: true}}}}
	f := &flowRun{Executor: &Executor{Backend: backend}, ctx: t.Context(), stop: t.Context()}
	up := Result{FrameUnit: "px", Elements: place(at("text", "Vikram", "", 100), Element{Role: keyboardRole, Y: 1200, Width: 1000, Height: 800})}
	if found, ok := f.targets(up, tapBeside("0", "Vikram"), []string{"0"}); ok || reads != 0 {
		t.Errorf("found %+v after %d reads of the keys", found, reads)
	}
}

func TestBesideNeverAnswersASystemDialog(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: place(Element{Role: systemDialogRole, Label: "Allow?", Width: 300, Height: 300}, at("text", "Location", "", 100), Element{Role: "button", Label: "Allow", X: 150, Y: 100, Width: 90, Height: 40, Blocks: true})}
	mustFail(t, play(t, s, tapBeside("Allow", "Location")), "not_sent", "--beside doesn't work for those")
	mustLog(t, s)
}

// What a password field holds is neither compared nor listed. Its name is a text like any other.
func TestBesideAndPasswords(t *testing.T) {
	t.Parallel()
	password := at("secure-text-field", "Password", "", 100)
	password.Value = "hunter2"
	show := Element{Role: "button", Label: "Show", ID: "show", X: 200, Y: 100, Width: 60, Height: 40, Blocks: true}
	screen := place(password, at("text", "hunter2", "", 100), show)
	message := refusal(t, tapBeside("Show", "hunter2"), screen)
	if !strings.Contains(message, `"Show" (beside "Password")`) || strings.Count(message, "hunter2") != 1 {
		t.Error(message)
	}
	s := &flowApp{screen: screen}
	mustWork(t, play(t, s, tapBeside("Show", "Password")))
	mustLog(t, s, "tap show")
}

func TestBesideInTheTrail(t *testing.T) {
	t.Parallel()
	s := &flowApp{screen: stacked(boxRow("Vikram", "", 100))}
	executor := &Executor{Backend: s, Observe: true}
	var done []StepDone
	executor.OnStep = func(step StepDone) { done = append(done, step) }
	mustFail(t, executor.Execute(t.Context(), steps(tapBeside("0", "Vikram"), typeBeside("0", "hunter2"))), "not_sent", `has "hunter2" beside it`)
	if len(done) != 2 || done[0].Request.Ref == "" || done[0].Request.Beside != "" || done[1].Request.Beside != "" || done[1].Request.Label != "" {
		t.Errorf("%+v", done)
	}
}

func TestBesideIsOnlyForAFlow(t *testing.T) {
	t.Parallel()
	for _, request := range []Request{tapBeside("0", "Vikram"), typeBeside("0", "Vikram"), {Op: "hold", Label: "0", Contains: true, Beside: "Vikram"}} {
		if err := steps(request).Validate(); err != nil {
			t.Errorf("%s: %v", request.Op, err)
		}
	}
	for _, request := range []Request{{Op: "taps", Targets: []string{"4"}, Gap: DefaultGap, Beside: "Vikram"}, {Op: "wait", Label: "0", Timeout: time.Second, Beside: "Vikram"}, {Op: "back", Beside: "Vikram"}, tapBeside("0", " "), tapBeside("e5", "Vikram"), {Op: "type", Label: "0", Text: "250", Contains: true, Beside: "Vikram"}} {
		if err := steps(request).Validate(); err == nil || strings.Contains(err.Error(), "Vikram") {
			t.Errorf("%s: %v", request.Op, err)
		}
	}
	for _, op := range []string{"tap", "hold", "type"} {
		if err := (Request{Op: op, Ref: "e5", Text: "250", Beside: "Vikram"}).Validate(); err == nil {
			t.Errorf("%s on a ref took --beside", op)
		}
	}
}

// A runner from before refuses fields that it doesn't know, so the text has to be in one of its own.
func TestAnOlderRunnerRefusesBeside(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(steps(typeBeside("0", "Vikram")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRequest(strings.NewReader(string(data))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"beside":"Vikram"`) {
		t.Fatalf("%s", data)
	}
	if _, err := DecodeRequest(strings.NewReader(strings.Replace(string(data), `"beside"`, `"unknown_here"`, 1))); err == nil {
		t.Error("a field that the runner doesn't know was accepted")
	}
	plain, _ := json.Marshal(steps(tap("0")))
	if strings.Contains(string(plain), "beside") {
		t.Errorf("a flow without it sends it: %s", plain)
	}
}
