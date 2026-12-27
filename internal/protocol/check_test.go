package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// reads is a backend that shows one screen after another and then stays on the last.
type reads struct {
	screens []Result
	// errs are the reads, by number from 0, that fail.
	errs map[int]error
	// every is how long each read takes.
	every time.Duration
	count int
}

func (b *reads) Call(_ context.Context, command Command) (Result, error) {
	if command.Op != "snapshot" {
		return Result{}, errors.New("a wait sent " + command.Op)
	}
	time.Sleep(b.every)
	index := b.count
	b.count++
	if err := b.errs[index]; err != nil {
		return Result{}, err
	}
	return b.screens[min(index, len(b.screens)-1)], nil
}

func (b *reads) Close() error { return nil }

// watched is a backend that says when its screen changes, so its first match has to hold still.
type watched struct{ *reads }

func (watched) WaitChange(context.Context, time.Duration) { time.Sleep(5 * time.Millisecond) }

func shown(role, label, value string) Element {
	return Element{Role: role, Label: label, Value: value, X: 10, Y: 20, Width: 200, Height: 40}
}

func screenWith(elements ...Element) Result { return Result{FrameUnit: "px", Elements: elements} }

func lower(element Element, by int) Element {
	element.Y += by
	return element
}

func waitFor(backend Backend, request Request) Response {
	request.Op = "wait"
	if request.Timeout == 0 {
		request.Timeout = 300 * time.Millisecond
	}
	return (&Executor{Backend: backend}).Execute(context.Background(), request)
}

func TestWaitChecks(t *testing.T) {
	password := shown("text-field", "Password", "hunter2")
	password.Secret = true
	custom := shown("other", "hunter2", "")
	custom.Secret = true
	inside := shown("text", "hunter2", "")
	keyboard := Element{Role: keyboardRole, X: 0, Y: 500, Width: 400, Height: 300, Order: 10, End: 12}
	key := Element{Role: "button", Label: "return", Value: "570", X: 10, Y: 600, Width: 40, Height: 40, Order: 11, End: 11}
	field := shown("text-field", "Expense amount", "₹450")
	for name, test := range map[string]struct {
		screen  Result
		request Request
		// want is the failure's message, or empty when the check is met.
		want string
	}{
		"contains, label":          {screenWith(shown("text", "Total ₹570 due", "")), Request{Label: "570", Contains: true}, ""},
		"contains, value":          {screenWith(shown("other", "Total", "₹570")), Request{Label: "570", Contains: true}, ""},
		"contains, no-break space": {screenWith(shown("other", "Total", "Rs\u00a0570")), Request{Label: "Rs 570", Contains: true}, ""},
		"contains, missing":        {screenWith(field), Request{Label: "570", Contains: true}, `Nothing on screen contained "570" within 300ms.`},
		"contains, other case":     {screenWith(shown("text", "saved", "")), Request{Label: "Saved", Contains: true}, `Nothing on screen contained "Saved" within 300ms.`},
		"contains, password":       {screenWith(password, inside), Request{Label: "hunter", Contains: true}, `Nothing on screen contained "hunter" within 300ms.`},
		"contains, custom secret":  {screenWith(custom), Request{Label: "hunter", Contains: true}, `Nothing on screen contained "hunter" within 300ms.`},
		"contains, password name":  {screenWith(password), Request{Label: "Pass", Contains: true}, ""},
		"contains, key":            {screenWith(field, keyboard, key), Request{Label: "retur", Contains: true}, `Nothing on screen contained "retur" within 300ms.`},

		"value":                       {screenWith(field), Request{Label: "Expense amount", HasValue: "₹450"}, ""},
		"value, no-break spaces":      {screenWith(shown("other", "Total", "1\u202f000\u00a0€")), Request{Label: "Total", HasValue: "1 000 €"}, ""},
		"value, asked with no-break":  {screenWith(shown("other", "Total", "5 €")), Request{Label: "Total", HasValue: "5\u00a0€"}, ""},
		"value, switch as digits":     {screenWith(shown("switch", "Wi-Fi", "1")), Request{Label: "Wi-Fi", HasValue: "on"}, ""},
		"value, one of several":       {screenWith(shown("other", "Total", "1"), lower(shown("other", "Total", "2"), 50)), Request{Label: "Total", HasValue: "2"}, ""},
		"value, other":                {screenWith(field), Request{Label: "Expense amount", HasValue: "₹570"}, `"Expense amount" is "₹450", not "₹570", after 300ms.`},
		"value, only a part":          {screenWith(field), Request{Label: "Expense amount", HasValue: "₹45"}, `"Expense amount" is "₹450", not "₹45", after 300ms.`},
		"value, only part of a label": {screenWith(field), Request{Label: "Expense", HasValue: "₹450"}, `"Expense" is not on screen after 300ms.`},
		"value, none":                 {screenWith(shown("text", "Total", "")), Request{Label: "Total", HasValue: "5"}, `"Total" has no value, not "5", after 300ms.`},
		"value, several others": {screenWith(shown("other", "T", "1"), lower(shown("other", "T", "2"), 50), lower(shown("other", "T", "2"), 100), lower(shown("other", "T", "3"), 150), lower(shown("other", "T", "4"), 200), lower(shown("other", "T", "6"), 250)),
			Request{Label: "T", HasValue: "5"}, `"T" is "1", "2", "3" and 2 more, not "5", after 300ms.`},
		"value, line break":        {screenWith(shown("text-view", "Note", "a\nb")), Request{Label: "Note", HasValue: "a"}, `"Note" is "a\nb", not "a", after 300ms.`},
		"value, long":              {screenWith(shown("text-view", "Note", strings.Repeat("a", 90))), Request{Label: "Note", HasValue: "a"}, `"Note" is "` + strings.Repeat("a", 80) + `…", not "a", after 300ms.`},
		"value, key":               {screenWith(field, keyboard, key), Request{Label: "return", HasValue: "x"}, `"return" is not on screen after 300ms.`},
		"value, right password":    {screenWith(password), Request{Label: "Password", HasValue: "hunter2"}, `"Password" is or may be a password field, so its value can't be compared.`},
		"value, wrong password":    {screenWith(password), Request{Label: "Password", HasValue: "x"}, `"Password" is or may be a password field, so its value can't be compared.`},
		"value, inside a password": {screenWith(password, shown("other", "Shown", "hunter2")), Request{Label: "Shown", HasValue: "x"}, `"Shown" is or may be a password field, so its value can't be compared.`},
		"value, password and text": {screenWith(shown("text", "Password", ""), Element{Role: "secure-text-field", Label: "Password", Value: "••", X: 10, Y: 200, Width: 90, Height: 40}),
			Request{Label: "Password", HasValue: "x"}, `"Password" is or may be a password field, so its value can't be compared.`},

		"gone":                    {screenWith(shown("text", "Ready", "")), Request{Label: "Loading", Gone: true, Timeout: 2 * time.Second}, ""},
		"gone, only a part":       {screenWith(shown("text", "Loading data", "")), Request{Label: "Loading", Gone: true, Timeout: 2 * time.Second}, ""},
		"gone, there":             {screenWith(shown("text", "Loading", "")), Request{Label: "Loading", Gone: true}, `"Loading" is still on screen after 300ms.`},
		"gone, there in lines":    {screenWith(shown("text", "Loading\nyour data", "")), Request{Label: "Loading your data", Gone: true}, `"Loading your data" is still on screen after 300ms.`},
		"gone, contains":          {screenWith(shown("text", "Ready", "")), Request{Label: "Load", Gone: true, Contains: true, Timeout: 2 * time.Second}, ""},
		"gone, contains, there":   {screenWith(shown("text", "Loading data", "")), Request{Label: "Load", Gone: true, Contains: true}, `"Load" is still on screen after 300ms.`},
		"gone, contains in value": {screenWith(field), Request{Label: "450", Gone: true, Contains: true}, `"450" is still on screen after 300ms.`},
		"gone, empty screen":      {screenWith(), Request{Label: "Loading", Gone: true}, `Could not tell within 300ms whether "Loading" is gone: nothing on the screen could be read.`},
		"gone, only a window":     {screenWith(shown("window", "App", "")), Request{Label: "Loading", Gone: true}, `Could not tell within 300ms whether "Loading" is gone: nothing on the screen could be read.`},
		"gone, dialog":            {screenWith(shown(systemDialogRole, "Allow photos?", "")), Request{Label: "Loading", Gone: true}, `Could not tell within 300ms whether "Loading" is gone: a system dialog is in front.`},
		"gone, other app":         {Result{Foreign: true, Elements: []Element{field}}, Request{Label: "Loading", Gone: true}, `Could not tell within 300ms whether "Loading" is gone: another app is in front.`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for kind, backend := range map[string]Backend{"plain": &reads{screens: []Result{test.screen}}, "watcher": watched{&reads{screens: []Result{test.screen}}}} {
				response := waitFor(backend, test.request)
				if test.want == "" {
					if response.Failure != nil || len(response.Elements) == 0 {
						t.Errorf("%s: %+v", kind, response.Failure)
					}
					continue
				}
				code := "wait_timeout"
				if strings.Contains(test.want, "password field") {
					code = "password_field"
				}
				if response.Failure == nil || response.Failure.Message != test.want || response.Failure.Code != code {
					t.Errorf("%s: got %+v, want %s: %s", kind, response.Failure, code, test.want)
				}
				if response.Changes != nil || len(response.Elements) != len(compact(hidePrivate(test.screen.Elements))) {
					t.Errorf("%s: the whole screen was not returned: %+v", kind, response.Result)
				}
			}
		})
	}
}

func TestGoneTakesMoreThanAMoment(t *testing.T) {
	loading, blank, other := screenWith(shown("text", "Loading", "")), screenWith(), screenWith(shown("text", "Title", ""))
	ready := screenWith(shown("text", "Ready", ""))
	foreign, dialog := ready, screenWith(shown(systemDialogRole, "Allow?", ""))
	foreign.Foreign = true
	unread := errors.New("no tree")
	for name, backend := range map[string]*reads{
		"an empty read":                 {screens: []Result{loading, blank, loading, loading, ready}},
		"a transition":                  {screens: []Result{loading, other, loading, loading, ready}},
		"empty reads for a while":       {screens: []Result{loading, blank, blank, blank, blank, loading, ready}, every: 60 * time.Millisecond},
		"another app for a while":       {screens: []Result{loading, foreign, foreign, foreign, foreign, loading, ready}, every: 60 * time.Millisecond},
		"a dialog for a while":          {screens: []Result{loading, dialog, dialog, dialog, dialog, loading, ready}, every: 60 * time.Millisecond},
		"failed reads for a while":      {screens: []Result{loading, loading, loading, loading, loading, loading, ready}, errs: map[int]error{1: unread, 2: unread, 3: unread, 4: unread}, every: 60 * time.Millisecond},
		"a failed read while it's gone": {screens: []Result{loading, other, other, other, loading, ready}, errs: map[int]error{2: unread}, every: 60 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			response := waitFor(backend, Request{Label: "Loading", Gone: true, Timeout: 5 * time.Second})
			if response.Failure != nil || response.Elements[0].Label != "Ready" {
				t.Fatalf("got %+v", response)
			}
		})
	}
}

func TestGoneSaysWhenItCouldNotRead(t *testing.T) {
	unread, all := errors.New("no tree"), map[int]error{}
	for index := range 1000 {
		all[index] = unread
	}
	response := waitFor(&reads{screens: []Result{screenWith()}, errs: all}, Request{Label: "Loading", Gone: true})
	if response.Failure == nil || response.Failure.Message != `Could not tell within 300ms whether "Loading" is gone. The screen could not be read: no tree` {
		t.Fatalf("got %+v", response.Failure)
	}
	delete(all, 0)
	response = waitFor(&reads{screens: []Result{screenWith(shown("text", "Ready", ""))}, errs: all}, Request{Label: "Loading", Gone: true})
	if response.Failure == nil || !strings.Contains(response.Failure.Message, "could not be read again: no tree. This is the last one") || len(response.Elements) != 1 {
		t.Fatalf("got %+v", response)
	}
}

func TestGoneNeedsTheSameApp(t *testing.T) {
	app, other := screenWith(shown("text", "Loading", "")), screenWith(shown("text", "Chrome", ""))
	app.App, other.App = "com.example.app", "com.android.chrome"
	e := &Executor{Backend: &reads{screens: []Result{app, other}}}
	see(t, e)
	response := e.Execute(context.Background(), Request{Op: "wait", Label: "Loading", Gone: true, Timeout: 400 * time.Millisecond})
	if response.Failure == nil || !strings.Contains(response.Failure.Message, "another app is in front") {
		t.Fatalf("got %+v", response)
	}
}

func TestGoneOnAScreenThatKeepsMoving(t *testing.T) {
	backend := &reads{}
	for index := range 1000 {
		element := shown("text", "Ready", "")
		element.X += index
		backend.screens = append(backend.screens, screenWith(element))
	}
	started := time.Now()
	if response := waitFor(backend, Request{Label: "Loading", Gone: true, Timeout: 5 * time.Second}); response.Failure != nil || time.Since(started) > 3*time.Second {
		t.Fatalf("after %s: %+v", time.Since(started), response.Failure)
	}
	// Gone for long enough counts too when the time runs out before the screen holds still.
	backend.count = 0
	if response := waitFor(backend, Request{Label: "Loading", Gone: true, Timeout: 450 * time.Millisecond}); response.Failure != nil {
		t.Fatal(response.Failure)
	}
}

func TestValueWaitsUntilItIsRight(t *testing.T) {
	was, is := screenWith(shown("other", "Total", "₹450")), screenWith(shown("other", "Total", "₹570"))
	backend := &reads{screens: []Result{was, was, was, is}}
	e := &Executor{Backend: backend}
	see(t, e)
	response := e.Execute(context.Background(), Request{Op: "wait", Label: "Total", HasValue: "₹570", Timeout: 5 * time.Second})
	if response.Failure != nil || response.Elements[0].Value != "₹570" || response.Changes == nil || len(response.Changes.Changed) != 1 {
		t.Fatalf("got %+v", response)
	}
}

func TestWaitCheckRequests(t *testing.T) {
	for _, request := range []Request{
		{Op: "wait", Label: "a", HasValue: "b", Gone: true, Timeout: time.Second},
		{Op: "wait", Label: "a", HasValue: "b", Contains: true, Timeout: time.Second},
		{Op: "wait", Gone: true, Timeout: time.Second},
		{Op: "see", Gone: true},
		{Op: "tap", Ref: "e1", Contains: true},
		{Op: "set", Setting: Appearance, Value: "dark", HasValue: "b"},
	} {
		if request.Validate() == nil {
			t.Errorf("accepted %+v", request)
		}
	}
	plain, err := json.Marshal(Request{Op: "wait", Label: "a", Timeout: time.Second})
	if err != nil || string(plain) != `{"op":"wait","label":"a","timeout":1000000000}` {
		t.Errorf("an older runner refuses a plain wait: %s, %v", plain, err)
	}
}
