package trail

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"niduslabs.dev/device/internal/protocol"
)

// leastContained is the shortest left out value that is also looked for inside longer texts.
const leastContained = 3

// filter takes out of a session's steps what must never be saved. It remembers the password fields
// it has seen, because a button that shows the password turns one into an ordinary field.
type filter struct {
	// sawSecret is set once the session has shown a password field. From then on a field that isn't
	// known from before could be that one, shown.
	sawSecret              bool
	secretRefs, secretIDs  map[string]bool
	ordinaryRefs, ordinary map[string]bool
	// secrets are the values left out in the current step.
	secrets []string
}

func newFilter() *filter {
	return &filter{secretRefs: map[string]bool{}, secretIDs: map[string]bool{}, ordinaryRefs: map[string]bool{}, ordinary: map[string]bool{}}
}

func holdsText(e protocol.Element) bool {
	switch e.Role {
	case "switch", "checkbox", "radio", "slider", "tab":
		return false
	}
	return protocol.IsField(e.Role) || e.Value != ""
}

func remember(set map[string]bool, key string) {
	if key != "" {
		set[key] = true
	}
}

// screen returns what may be saved of a view.
func (f *filter) screen(view *protocol.View) Screen {
	saved := Screen{Kind: kindScreen, App: view.App, Window: view.Window, Elements: []Element{}}
	couldBeShown := f.sawSecret
	var private []protocol.Element
	var hidden []string
	for _, element := range view.Raw {
		if element.Role == "keyboard" {
			saved.Keyboard = true
		}
		if element.Private() {
			private = append(private, element)
			f.sawSecret = true
			remember(f.secretIDs, element.ID)
			f.secret(element.Value)
			f.secret(string(element.Hidden))
		}
	}
	ids := map[string]int{}
	for _, element := range view.Shown {
		if element.Private() {
			f.sawSecret = true
			remember(f.secretRefs, element.Ref)
			remember(f.secretIDs, element.ID)
		}
		if holdsText(element) {
			ids[element.ID]++
		}
	}
	inPrivate := func(element protocol.Element) bool {
		return !element.Private() && slices.ContainsFunc(private, func(field protocol.Element) bool { return field.Contains(element) })
	}
	for _, element := range view.Raw {
		if inPrivate(element) || protocol.OnKeyboard(element, view.Raw, view.Unit) {
			hidden = append(hidden, strings.Join(strings.Fields(element.Label), " "), element.Value)
		}
		if inPrivate(element) {
			f.secret(element.Label)
			f.secret(element.Value)
			f.secret(string(element.Hidden))
		}
	}
	for _, element := range view.Shown {
		if protocol.OnKeyboard(element, view.Raw, view.Unit) {
			saved.Keyboard = true
			continue
		}
		kept := Element{Element: element.WithSeenFrame()}
		kept.Order, kept.End, kept.Blocks, kept.Hidden = 0, 0, false, ""
		switch {
		case inPrivate(element):
			kept.Label, kept.LeftOut = "", true
		case element.Private():
			kept.LeftOut = true
			if !protocol.IsField(element.Role) {
				// What isn't a field has its text as its label.
				f.secret(element.Label)
				kept.Label = ""
			}
		case !holdsText(element):
		case f.secretRefs[element.Ref] || f.secretIDs[element.ID]:
			kept.LeftOut = true
		case !couldBeShown || f.ordinaryRefs[element.Ref] || f.ordinary[element.ID] && ids[element.ID] == 1:
			remember(f.ordinaryRefs, element.Ref)
			remember(f.ordinary, element.ID)
		default:
			kept.LeftOut = true
		}
		if kept.LeftOut {
			f.secret(element.Value)
			kept.Value = ""
		}
		saved.Elements = append(saved.Elements, kept)
	}
	for index := range saved.Elements {
		element := &saved.Elements[index]
		if slices.Contains(hidden, element.Detail) {
			element.Detail = ""
		}
		for _, text := range []*string{&element.Label, &element.Value, &element.Detail} {
			if f.repeats(*text) {
				*text, element.LeftOut = "", true
			}
		}
	}
	return saved
}

func (f *filter) secret(value string) {
	if value != "" && !slices.Contains(f.secrets, value) {
		f.secrets = append(f.secrets, value)
	}
}

// repeats reports whether text has a left out value in it.
func (f *filter) repeats(text string) bool {
	return text != "" && slices.ContainsFunc(f.secrets, func(secret string) bool {
		return text == secret || utf8.RuneCountInString(secret) >= leastContained && strings.Contains(text, secret)
	})
}

func (f *filter) text(text string) string {
	if f.repeats(text) {
		return ""
	}
	return text
}

// withRefs gives a screen read before an action the refs of the elements that were printed the
// same, so that the filter knows its fields again.
func withRefs(before, printed *protocol.View) *protocol.View {
	if printed == nil {
		return before
	}
	known := *before
	known.Shown = slices.Clone(before.Shown)
	for index := range known.Shown {
		element := &known.Shown[index]
		for _, other := range printed.Shown {
			if element.Role == other.Role && element.ID == other.ID && element.Label == other.Label &&
				element.X == other.X && element.Y == other.Y && element.Width == other.Width && element.Height == other.Height {
				element.Ref = other.Ref
				break
			}
		}
	}
	return &known
}

var (
	userinfo = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]*:(?://)?)?.*@`)
	tail     = regexp.MustCompile(`(?is)(?:[?#]|%3f|%23).*`)
)

// withoutSecrets takes the query, fragment and userinfo out of a link. It works on the text, because
// a link that can't be parsed can hold them too. Where it can't tell, it takes out more.
func withoutSecrets(link string) string {
	link = tail.ReplaceAllString(link, "")
	return userinfo.ReplaceAllString(link, "$1")
}

// step turns a call into what may be saved of it, and the screens it refers to.
func (f *filter) step(call Call) (step Step, printed, before, after *Screen) {
	f.secrets = nil
	request, response, observed := call.Request, call.Response, call.Observed
	if observed.Printed != nil {
		printed = pointer(f.screen(observed.Printed))
	}
	if observed.Before != nil {
		before = pointer(f.screen(withRefs(observed.Before, observed.Printed)))
	}
	if observed.After != nil {
		after = pointer(f.screen(observed.After))
	}
	step = Step{
		Kind: kindStep, Number: call.number, Time: call.Started, Milliseconds: call.Took.Milliseconds(), Op: request.Op, FlowLine: call.FlowLine,
		App: withoutSecrets(request.App), Ref: request.Ref, Expect: f.text(request.Expect), Direction: request.Direction,
		Path: request.Path, Label: f.text(request.Label), Filter: request.Filter, Frames: request.Frames, Trace: request.Trace,
		Setting: request.Setting, Value: request.Value, Sent: observed.Sent,
		Note: f.text(response.Note), FrameTimes: response.Frames, TraceResult: response.Trace,
	}
	if request.Timeout > 0 {
		step.Timeout = request.Timeout.String()
	}
	if request.Last > 0 {
		step.Last = request.Last.String()
	}
	if response.Changes != nil {
		step.Changes, step.Moved = true, response.Changes.Moved
	}
	if printed != nil && request.Ref != "" {
		if index := slices.IndexFunc(printed.Elements, func(e Element) bool { return e.Ref == request.Ref }); index >= 0 {
			step.Element = pointer(printed.Elements[index])
		} else if slices.ContainsFunc(observed.Printed.Shown, func(e protocol.Element) bool { return e.Ref == request.Ref }) {
			step.Ref, step.Keyboard = "", true
		}
	}
	if observed.Sent && !step.Keyboard && (observed.X != 0 || observed.Y != 0) {
		step.Points = [][2]int{{observed.X, observed.Y}}
		if observed.X2 != 0 || observed.Y2 != 0 {
			step.Points = append(step.Points, [2]int{observed.X2, observed.Y2})
		}
	}
	unsaved := false
	if request.Op == "taps" {
		if unsaved = !f.taps(&step, printed, call); unsaved {
			// The label can hold what the keys typed.
			step.Expect = ""
		}
	}
	quiet := step.Keyboard || unsaved || step.App != request.App
	if call.FlowLine > 0 && request.Ref == "" && (request.Op == "tap" || request.Op == "hold") {
		// The label of a step whose target wasn't found could be part of a text, and the message has it.
		quiet = true
	}
	switch request.Op {
	case "wait":
		// The message repeats what was asked for and the value that was there instead.
		quiet = !f.check(&step, request, printed, after)
	case "type":
		quiet = true
		// The field may have turned out to be a password field only on a later screen of this step.
		if step.Element != nil && !step.Element.LeftOut && !f.secretRefs[request.Ref] && !f.secretIDs[step.Element.ID] {
			step.Characters = pointer(utf8.RuneCountInString(request.Text))
		}
	case "logs":
		quiet = true
		step.Size = pointer(len(response.Text))
	case "react":
		quiet = true
		step.Size = pointer(len(response.Components) + response.Omitted)
	}
	if !quiet {
		step.Text = f.text(response.Text)
	}
	if quiet {
		step.Note = ""
	}
	if response.Failure != nil {
		step.Code = response.Failure.Code
		if !quiet {
			step.Message = f.text(response.Failure.Message)
		}
	}
	return step, printed, before, after
}

// check saves what a wait looked for, and reports whether it could save all of it. A label is saved
// like any other. A text or value that was typed could be private, so it is saved only where the
// screen shows that it isn't.
func (f *filter) check(step *Step, request protocol.Request, printed, after *Screen) bool {
	check := request.Check()
	step.Contains, step.Gone = check.Contains, check.Gone
	switch {
	case check.Contains:
		if !shows(printed, check) && !shows(after, check) {
			step.Label = ""
		}
	case check.Value != "":
		step.HasValue = pointer("")
		if step.Label == "" || f.repeats(check.Value) || !ordinaryValue(after, check.Label) {
			return false
		}
		step.HasValue = &check.Value
	}
	return step.Label != ""
}

// shows reports whether the saved part of a screen has the check's text in it.
func shows(screen *Screen, check protocol.Check) bool {
	return screen != nil && slices.ContainsFunc(screen.Elements, func(element Element) bool {
		return check.In(element.Label) || check.In(element.Value)
	})
}

// ordinaryValue reports whether the values of the elements with this label are all saved with the
// screen. An element that isn't a field and has no value may be one whose value a backend held back.
func ordinaryValue(screen *Screen, label string) bool {
	if screen == nil {
		return false
	}
	found := false
	for _, element := range screen.Elements {
		if element.Label != strings.Join(strings.Fields(label), " ") {
			continue
		}
		if element.LeftOut || element.Value == "" && !protocol.IsField(element.Role) {
			return false
		}
		found = true
	}
	return found
}

// taps saves the targets of a run of taps, and reports whether it could. How many there were isn't saved
// either when they were keys of the software keyboard.
func (f *filter) taps(step *Step, printed *Screen, call Call) bool {
	request, observed := call.Request, call.Observed
	step.Gap = request.Gap.String()
	if printed == nil || len(observed.Taps) != len(request.Targets) {
		return false
	}
	taps := make([]Tap, 0, len(observed.Taps))
	for index, touched := range observed.Taps {
		if touched.Key {
			step.Keyboard = true
			return false
		}
		found := slices.IndexFunc(printed.Elements, func(e Element) bool { return e.Ref == touched.Ref })
		if found < 0 {
			step.Keyboard = true
			return false
		}
		tap := Tap{Target: request.Targets[index], Element: printed.Elements[found]}
		if tap.Element.LeftOut || f.repeats(tap.Target) {
			tap.Target = touched.Ref + protocol.TapSuffix(tap.Target)
		}
		if observed.Sent {
			tap.X, tap.Y = touched.X, touched.Y
		}
		taps = append(taps, tap)
	}
	step.Taps, step.TapResult = taps, call.Response.Taps
	return true
}

func pointer[T any](value T) *T { return &value }
