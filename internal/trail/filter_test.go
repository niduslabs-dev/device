package trail

import (
	"encoding/json"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

const marker = "MARKERq7x"

func field(ref, id, value string, y int) protocol.Element {
	return protocol.Element{Ref: ref, Role: "text-field", ID: id, Label: "Field " + id, Value: value, X: 10, Y: y, Width: 300, Height: 40}
}

func secureField(ref, id, value string, y int) protocol.Element {
	element := field(ref, id, value, y)
	element.Role = "secure-text-field"
	return element
}

func viewOf(elements ...protocol.Element) *protocol.View {
	return &protocol.View{Unit: "point", Raw: elements, Shown: elements}
}

// written is what a call leaves in the file, as one text.
func written(t *testing.T, f *filter, call Call) (Step, string) {
	t.Helper()
	step, printed, before, after := f.step(call)
	data, err := json.Marshal([]any{step, printed, before, after})
	if err != nil {
		t.Fatal(err)
	}
	return step, string(data)
}

func mustLack(t *testing.T, text, secret string) {
	t.Helper()
	if strings.Contains(text, secret) {
		t.Fatalf("%q was saved: %s", secret, text)
	}
}

func TestTypedTextIsOnlyALength(t *testing.T) {
	step, text := written(t, newFilter(), Call{
		Request:  protocol.Request{Op: "type", Ref: "e1", Text: marker},
		Response: protocol.Response{Failure: &protocol.Failure{Code: "outcome_unknown", Message: "fill " + marker}},
		Observed: protocol.Observed{Printed: viewOf(field("e1", "name", "", 10)), Sent: true, X: 5, Y: 5},
	})
	mustLack(t, text, marker)
	if step.Characters == nil || *step.Characters != len(marker) || step.Code != "outcome_unknown" {
		t.Fatalf("got %+v", step)
	}
}

func TestPasswordFields(t *testing.T) {
	androidPassword := field("e1", "pw", marker, 10)
	androidPassword.Secret = true
	custom := protocol.Element{Ref: "e1", Role: "other", Label: marker, Secret: true, X: 10, Y: 10, Width: 300, Height: 40}
	for name, password := range map[string]protocol.Element{
		"iOS": secureField("e1", "pw", marker, 10), "Android": androidPassword, "a view with its text as its label": custom,
	} {
		t.Run(name, func(t *testing.T) {
			inside := protocol.Element{Ref: "e2", Role: "text", Label: marker, X: 20, Y: 15, Width: 50, Height: 20}
			beside := protocol.Element{Ref: "e3", Role: "button", Label: "Show", Detail: marker, X: 320, Y: 10, Width: 40, Height: 40}
			step, text := written(t, newFilter(), Call{
				Request: protocol.Request{Op: "type", Ref: "e1", Text: "sevenee", Expect: marker},
				Response: protocol.Response{
					Result: protocol.Result{Note: "now " + marker},
				},
				Observed: protocol.Observed{Printed: viewOf(password, inside, beside), Before: viewOf(password), After: viewOf(password, inside, beside)},
			})
			mustLack(t, text, marker)
			mustLack(t, text, "characters")
			if step.Element == nil || !step.Element.LeftOut {
				t.Fatalf("the element doesn't say its value was left out: %+v", step.Element)
			}
		})
	}
}

// The executor has already put dots in a password field. What was there still has to go from other texts.
func TestHiddenTextIsLookedForElsewhere(t *testing.T) {
	password := secureField("e1", "pw", "•••••••", 10)
	password.Hidden = protocol.HiddenText(marker)
	inside := protocol.Element{Ref: "e2", Role: "other", Hidden: protocol.HiddenText("Inside" + marker), X: 20, Y: 15, Width: 50, Height: 20}
	repeats := protocol.Element{Ref: "e3", Role: "text", Label: "You typed " + marker, X: 10, Y: 200, Width: 300, Height: 20}
	_, text := written(t, newFilter(), Call{
		Request:  protocol.Request{Op: "see"},
		Response: protocol.Response{Result: protocol.Result{Note: "now " + marker}},
		Observed: protocol.Observed{After: viewOf(password, inside, repeats)},
	})
	mustLack(t, text, marker)
}

func TestTypeWithoutAKnownFieldHasNoLength(t *testing.T) {
	step, _ := written(t, newFilter(), Call{Request: protocol.Request{Op: "type", Ref: "e9", Text: marker}, Observed: protocol.Observed{Printed: viewOf(field("e1", "a", "", 10))}})
	if step.Characters != nil {
		t.Fatal("the length was saved without knowing the field")
	}
}

func TestShownPasswordStaysLeftOut(t *testing.T) {
	login := viewOf(field("e1", "email", "me", 10), secureField("e2", "pw", "•••", 60))
	for name, shown := range map[string]protocol.Element{
		"same ref":           field("e2", "", marker, 60),
		"same id":            field("e7", "pw", marker, 60),
		"a new field":        field("e7", "", marker, 60),
		"a new field and id": field("e7", "pw-visible", marker, 60),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFilter()
			_, first := written(t, f, Call{Request: protocol.Request{Op: "see"}, Observed: protocol.Observed{After: login}})
			if !strings.Contains(first, `"value":"me"`) {
				t.Fatalf("the field beside the password lost its value: %s", first)
			}
			label := protocol.Element{Ref: "e8", Role: "text", Label: "Your password is " + marker, X: 10, Y: 200, Width: 300, Height: 20}
			unprinted := shown
			unprinted.Ref = ""
			_, text := written(t, f, Call{Request: protocol.Request{Op: "tap", Ref: "e1"}, Observed: protocol.Observed{
				Printed: login, Before: viewOf(unprinted), After: viewOf(field("e1", "email", "me", 10), shown, label),
			}})
			mustLack(t, text, marker)
			if !strings.Contains(text, `"value":"me"`) {
				t.Fatal("a field known from before lost its value")
			}
		})
	}
}

func TestLinksLoseTheirSecrets(t *testing.T) {
	for link, want := range map[string]string{
		"myapp://path?token=" + marker:                 "myapp://path",
		"myapp://path#" + marker:                       "myapp://path",
		"https://me:" + marker + "@host/path":          "https://host/path",
		"https://me:a/" + marker + "@host/path":        "https://host/path",
		"mailto:" + marker + "@host":                   "mailto:host",
		"myapp://path%3Ftoken=" + marker:               "myapp://path",
		"https://[bad?x=" + marker:                     "https://[bad",
		"exp+app://client/?url=http%3A%2F%2F" + marker: "exp+app://client/",
	} {
		for _, op := range []string{"open", "relaunch"} {
			step, text := written(t, newFilter(), Call{
				Request:  protocol.Request{Op: op, App: link},
				Response: protocol.Response{Failure: &protocol.Failure{Code: "outcome_unknown", Message: "could not open " + link}},
			})
			mustLack(t, text, marker)
			if step.App != want {
				t.Errorf("%s became %s, want %s", link, step.App, want)
			}
		}
	}
	step, _ := written(t, newFilter(), Call{Request: protocol.Request{Op: "open", App: "com.example.app"}, Response: protocol.Response{Failure: &protocol.Failure{Code: "x", Message: "not installed"}}})
	if step.App != "com.example.app" || step.Message != "not installed" {
		t.Fatalf("a plain app lost something: %+v", step)
	}
}

func TestLogsAndReactAreOnlyASize(t *testing.T) {
	fail := &protocol.Failure{Code: "read_failed", Message: marker}
	step, text := written(t, newFilter(), Call{Request: protocol.Request{Op: "logs"}, Response: protocol.Response{Result: protocol.Result{Text: marker, Note: marker}, Failure: fail}})
	mustLack(t, text, marker)
	if *step.Size != len(marker) {
		t.Fatalf("size %d", *step.Size)
	}
	step, text = written(t, newFilter(), Call{Request: protocol.Request{Op: "react"}, Response: protocol.Response{Result: protocol.Result{Components: []protocol.Component{{Name: marker}}, Omitted: 2}, Failure: fail}})
	mustLack(t, text, marker)
	if *step.Size != 3 {
		t.Fatalf("size %d", *step.Size)
	}
}

func TestKeyboardIsNeverSaved(t *testing.T) {
	keyboard := protocol.Element{Role: "keyboard", X: 0, Y: 500, Width: 400, Height: 300, Order: 10, End: 13}
	key := protocol.Element{Ref: "e5", Role: "other", Label: marker, ID: marker, X: 123, Y: 517, Width: 30, Height: 40, Order: 11, End: 11, Blocks: true}
	bar := protocol.Element{Role: "other", Label: "Typing Predictions", X: 0, Y: 400, Width: 400, Height: 44, Order: 2, End: 2}
	word := protocol.Element{Ref: "e6", Role: "other", Label: marker, X: 0, Y: 400, Width: 100, Height: 44, Order: 3, End: 3}
	above := protocol.Element{Ref: "e7", Role: "other", Label: marker, X: 0, Y: 460, Width: 100, Height: 40, Order: 14, End: 14}
	covered := protocol.Element{Ref: "e8", Role: "button", Label: "Save", Detail: marker, X: 0, Y: 600, Width: 100, Height: 40, Order: 1, End: 1}
	view := &protocol.View{Unit: "point", Raw: []protocol.Element{covered, bar, word, keyboard, key, above}, Shown: []protocol.Element{covered, bar, word, key, above}}
	for _, op := range []string{"tap", "hold", "swipe"} {
		step, text := written(t, newFilter(), Call{
			Request:  protocol.Request{Op: op, Ref: "e5"},
			Response: protocol.Response{Failure: &protocol.Failure{Code: "not_sent", Message: marker}},
			Observed: protocol.Observed{Printed: view, Before: view, After: view, Sent: true, X: 123, Y: 517},
		})
		mustLack(t, text, marker)
		for _, trace := range []string{"123", "517", `"e5"`, "Predictions"} {
			mustLack(t, text, trace)
		}
		if !step.Keyboard || !strings.Contains(text, `"Save"`) {
			t.Fatalf("got %s", text)
		}
	}
}

// A run of taps is saved with its targets, unless one is a keyboard key or a word that isn't on the
// screen. Those could be a text, so then neither the targets nor their number is saved.
func TestTapsAreSavedWithoutKeys(t *testing.T) {
	keyboard := protocol.Element{Role: "keyboard", X: 0, Y: 500, Width: 400, Height: 300, Order: 10, End: 13}
	key := protocol.Element{Ref: "e5", Role: "other", Label: marker, X: 123, Y: 517, Width: 30, Height: 40, Order: 11, End: 11, Blocks: true}
	save := protocol.Element{Ref: "e8", Role: "button", Label: "Save", X: 0, Y: 100, Width: 100, Height: 40, Order: 1, End: 1}
	elements := []protocol.Element{save, keyboard, key}
	view := &protocol.View{Unit: "point", Raw: elements, Shown: []protocol.Element{save, key}}
	onSave, onKey := protocol.ObservedTap{Ref: "e8", X: 50, Y: 120}, protocol.ObservedTap{Ref: "e5", X: 138, Y: 537}
	run := &protocol.TapRun{Taps: 47, GapMS: 100}
	expect := "Saved"
	call := func(targets []string, taps ...protocol.ObservedTap) Call {
		response := protocol.Response{Result: protocol.Result{Note: marker, Taps: run}}
		if taps == nil {
			response = protocol.Response{Failure: &protocol.Failure{Code: "stale_ref", Message: marker}}
		}
		return Call{
			Request:  protocol.Request{Op: "taps", Targets: targets, Gap: protocol.DefaultGap, Expect: expect},
			Response: response,
			Observed: protocol.Observed{Printed: view, Before: view, After: view, Sent: taps != nil, Taps: taps},
		}
	}
	step, _ := written(t, newFilter(), call([]string{"Save:x46", "e8"}, onSave, onSave))
	if len(step.Taps) != 2 || step.Taps[0].Target != "Save:x46" || step.Taps[1].X != 50 || step.TapResult != run || step.Keyboard || step.Expect != "Saved" {
		t.Fatalf("got %+v", step)
	}
	expect = marker
	for name, private := range map[string]Call{
		"only keys":         call([]string{marker, "e5:x46"}, onKey, onKey),
		"a key among them":  call([]string{"Save", marker}, onSave, onKey),
		"unprinted keys":    call([]string{"Save", marker}, onSave, protocol.ObservedTap{X: 138, Y: 537, Key: true}),
		"not on the screen": call([]string{"Save", marker}),
	} {
		step, text := written(t, newFilter(), private)
		mustLack(t, text, marker)
		for _, trace := range []string{"138", "537", `"e5"`, "46", "47", `"target"`} {
			mustLack(t, text, trace)
		}
		if step.Keyboard != private.Observed.Sent || step.Code == "" == (private.Response.Failure != nil) {
			t.Errorf("%s: got %+v", name, step)
		}
	}
}

func TestPointsAndArguments(t *testing.T) {
	step, _ := written(t, newFilter(), Call{Request: protocol.Request{Op: "swipe", Direction: "up"}, Observed: protocol.Observed{Sent: true, X: 1, Y: 2, X2: 3, Y2: 4}})
	if len(step.Points) != 2 || step.Points[1] != [2]int{3, 4} || step.Direction != "up" {
		t.Fatalf("got %+v", step)
	}
	step, _ = written(t, newFilter(), Call{Request: protocol.Request{Op: "tap", Ref: "e1"}, Observed: protocol.Observed{X: 1, Y: 2}})
	if step.Points != nil || step.Sent {
		t.Fatal("a tap that wasn't sent has a point")
	}
}

func TestWaitChecksAreSavedOnlyWhereTheScreenIs(t *testing.T) {
	password, other := secureField("e1", "pw", "hunter2", 10), field("e2", "name", "Asha", 60)
	held := protocol.Element{Ref: "e3", Role: "other", Label: "PIN code", X: 10, Y: 110, Width: 300, Height: 40}
	for name, test := range map[string]struct {
		request  protocol.Request
		elements []protocol.Element
		saved    bool
	}{
		"ordinary field":               {protocol.Request{Label: "Field name", HasValue: marker}, []protocol.Element{other}, true},
		"password field":               {protocol.Request{Label: "Field pw", HasValue: marker}, []protocol.Element{password}, false},
		"beside a password field":      {protocol.Request{Label: "Field name", HasValue: marker}, []protocol.Element{password, other}, true},
		"value a backend held back":    {protocol.Request{Label: "PIN code", HasValue: marker}, []protocol.Element{held}, false},
		"no such element":              {protocol.Request{Label: "Else", HasValue: marker}, []protocol.Element{other}, false},
		"no screen":                    {protocol.Request{Label: "Field name", HasValue: marker}, nil, false},
		"contained text not on it":     {protocol.Request{Label: marker, Contains: true}, []protocol.Element{other}, false},
		"contained text on it":         {protocol.Request{Label: marker, Contains: true}, []protocol.Element{field("e2", "name", "a "+marker, 60)}, true},
		"contained text in a password": {protocol.Request{Label: marker, Contains: true, Gone: true}, []protocol.Element{secureField("e1", "pw", "a "+marker, 10)}, false},
		"a password in the value":      {protocol.Request{Label: "Field name", HasValue: marker + "hunter2"}, []protocol.Element{password, other}, false},
	} {
		t.Run(name, func(t *testing.T) {
			test.request.Op = "wait"
			call := Call{Request: test.request, Response: protocol.Response{Failure: &protocol.Failure{Code: "wait_timeout", Message: "not " + marker}}}
			if test.elements != nil {
				call.Observed.After = viewOf(test.elements...)
			}
			step, text := written(t, newFilter(), call)
			if strings.Contains(text, marker) != test.saved || (step.Message != "") != test.saved {
				t.Fatalf("saved = %v, want %v: %s", !test.saved, test.saved, text)
			}
			if step.Code != "wait_timeout" || step.Contains != test.request.Contains || step.Gone != test.request.Gone ||
				(step.HasValue != nil) != (test.request.HasValue != "") {
				t.Fatalf("the check is not in the step: %+v", step)
			}
		})
	}
}

func TestWaitValueOfAFieldThatCouldBeAShownPassword(t *testing.T) {
	f := newFilter()
	written(t, f, Call{Request: protocol.Request{Op: "see"}, Observed: protocol.Observed{After: viewOf(secureField("e1", "pw", "hunter2", 10))}})
	step, text := written(t, f, Call{
		Request:  protocol.Request{Op: "wait", Label: "Field new", HasValue: marker},
		Response: protocol.Response{Failure: &protocol.Failure{Code: "wait_timeout", Message: "is " + marker}},
		Observed: protocol.Observed{After: viewOf(field("e2", "new", "x"+marker, 10))},
	})
	mustLack(t, text, marker)
	if step.HasValue == nil || step.Label != "Field new" {
		t.Fatalf("got %+v", step)
	}
}
