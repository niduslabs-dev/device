package protocol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// targetTimeout is how long a step of a flow waits for its target.
const targetTimeout = 10 * time.Second

// StepDone is a finished step of a flow, as a call of its own would have been.
type StepDone struct {
	Line     int
	Request  Request
	Response Response
	Observed Observed
	Started  time.Time
	Took     time.Duration
}

// lastAction is the last action of a flow, whose effect may not be on the screen yet.
type lastAction struct {
	// before is the screen it was aimed at. known is false when that couldn't be read.
	before Result
	known  bool
	at     time.Time
	// gesture is set for a scroll or swipe, which leaves most elements there and moves them.
	gesture bool
	// inert is set when the backend knows that nothing was there to react to it.
	inert bool
	// opened is what an open of a running app opened, and empty for the other actions. reloaded is set
	// once the app has gone blank for so long that it has reloaded, as in firstScreen.
	opened   string
	reloaded bool
	// reacted is set once a read after the action differs from before.
	reacted bool
	// step is the place of the action's step in the flow's report.
	step int
}

// flowRun is one run of a flow.
type flowRun struct {
	*Executor
	// ctx never ends early, so that no action is cut short. stop ends when the caller goes away.
	ctx, stop context.Context
	deadline  time.Time
	// pending is nil when the screen is known to have settled since the last action.
	pending *lastAction
	// front is the app the flow is about, where the backend knows it. It is empty after an open.
	front string
	// unreadable is set after a stop, which leaves no app to read.
	unreadable bool
	report     *Flow
}

// run runs a flow. ctx stops it before its next step, never in the middle of one.
func (e *Executor) run(ctx context.Context, request Request) Response {
	started := time.Now()
	f := &flowRun{Executor: e, ctx: context.WithoutCancel(ctx), stop: ctx, deadline: started.Add(MaxFlowLength)}
	if !e.screen.Foreign && !showsDialog(e.screen) {
		f.front = e.screen.App
	}
	e.inFlow = true
	defer func() { e.inFlow = false }()
	report := &Flow{}
	f.report = report
	var response Response
	for _, step := range request.Steps {
		stepStarted := time.Now()
		e.observed = Observed{Printed: e.view}
		saved, refusal := step.Request, Response{}
		if refusal = f.interrupted(); refusal.Failure == nil {
			saved, response = f.step(step.Request)
		} else {
			response = refusal
		}
		took := time.Since(stepStarted)
		if e.OnStep != nil {
			e.OnStep(StepDone{Line: step.Line, Request: saved, Response: response, Observed: e.Observed(), Started: stepStarted, Took: took})
		}
		result := FlowResult{Line: step.Line, Milliseconds: took.Milliseconds(), Path: response.Path, Note: joinNotes(response.Text, response.Note), Failed: response.Failure != nil}
		report.Steps = append(report.Steps, result)
		if response.Failure != nil {
			break
		}
	}
	failed := response.Failure
	if failed == nil || len(response.Elements) == 0 && failed.Code != "backend_stopped" && failed.Code != "cancelled" {
		response = f.lastScreen()
	}
	if failed != nil {
		response.Failure = failed
	}
	response.Path, response.Text = "", ""
	report.Milliseconds = time.Since(started).Milliseconds()
	response.Flow = report
	return response
}

// interrupted says why the flow can't go on, if it can't.
func (f *flowRun) interrupted() Response {
	switch {
	case f.stop.Err() != nil:
		return failure("cancelled", "the flow was stopped, so nothing was sent for this step or any after it.")
	case !time.Now().Before(f.deadline):
		return failure("flow_too_long", "the flow reached its limit of %s, so nothing was sent for this step or any after it.", MaxFlowLength)
	}
	return Response{}
}

// lastScreen reads the screen once it has settled, to print it whole.
func (f *flowRun) lastScreen() Response {
	if f.unreadable {
		return Response{}
	}
	seen := f.settled(false)
	if !seen.read {
		return failure("screen_unread", "Every step was done, but the screen could not be read: %v\nRun see.", seen.err)
	}
	screen, pending := seen.screen, f.pending
	loading := pending != nil && pending.opened != "" && !screen.Foreign && !appIsUp(screen) && (pending.reloaded || isBlank(screen))
	result := full(f.publish(f.holdStill(f.ctx, screen), f.last(), ""))
	if loading {
		result.Note = loadingNote
	}
	return Response{Result: result}
}

// step runs one step. It returns the request as the trail is to have it, with the ref of its target.
func (f *flowRun) step(request Request) (Request, Response) {
	switch request.Op {
	case "tap", "taps", "hold", "type":
		return f.touch(request)
	case "wait":
		return request, f.wait(request.Check(), request.Timeout, "wait_timeout", "")
	case "set":
		if f.settled(false).cancelled {
			return request, f.interrupted()
		}
		response := f.set(f.ctx, request.Setting, request.Value)
		f.pending = nil
		return request, response
	case "stop":
		if f.settled(false).cancelled {
			return request, f.interrupted()
		}
		response := f.Executor.stop(f.ctx, request.App)
		f.pending, f.unreadable = nil, response.Failure == nil
		return request, response
	case "shot":
		if seen := f.settled(false); seen.cancelled {
			return request, f.interrupted()
		}
		ctx, cancel := context.WithTimeout(f.ctx, actionTimeout)
		defer cancel()
		result, err := f.Backend.Call(ctx, Command{Op: "screenshot", Path: request.Path})
		if err != nil {
			return request, readFailure(err)
		}
		return request, Response{Result: result}
	}
	return request, f.untargeted(request)
}

// untargeted runs a step that has no target: open, relaunch, home, back, hide-keyboard, scroll or swipe.
func (f *flowRun) untargeted(request Request) Response {
	opens := request.Op == "open" || request.Op == "relaunch"
	var before Result
	known := false
	if f.pending != nil {
		seen := f.settled(true)
		if seen.cancelled {
			return f.interrupted()
		}
		before, known = seen.screen, seen.read
	} else if !f.unreadable {
		screen, err := f.readBefore(f.ctx)
		before, known = screen, err == nil
	}
	if !opens && known && showsDialog(before) {
		return dialogInFront()
	}
	command := Command{Op: request.Op, App: request.App, Direction: request.Direction}
	timeout := actionTimeout
	switch {
	case opens:
		timeout = OpenTimeout
	case isGesture(request.Op):
		var refusal Response
		var ok bool
		if command, before, refusal, ok = f.clearOfKeyboard(f.ctx, command, Element{}); !ok {
			return refusal
		}
		known = true
		if showsDialog(before) {
			return dialogInFront()
		}
	}
	acted, err := f.send(command, timeout)
	if errors.Is(err, ErrNotSent) && request.Op == "hide-keyboard" && strings.HasSuffix(err.Error(), noKeyboard) {
		return Response{Result: Result{Note: "No keyboard is up, so nothing was sent."}}
	}
	if err != nil {
		return f.actionFailure(request.Op, err)
	}
	f.unreadable = false
	if opens {
		f.forget()
		f.front = ""
		if acted.Launch > 0 {
			// A starting app can show a screen of controls that it then replaces.
			f.pending = nil
			response := f.firstScreen(f.ctx, before, acted.Launch, request.App)
			response.Note = joinNotes(acted.Note, response.Note)
			return response
		}
	}
	f.pending = &lastAction{before: before, known: known, at: time.Now(), gesture: isGesture(request.Op), inert: acted.Inert}
	if opens {
		f.pending.opened, f.pending.step = request.App, len(f.report.Steps)
	}
	return Response{Result: Result{Note: acted.Note}}
}

func dialogInFront() Response {
	return failure("not_sent", "a system dialog is in front, so nothing was sent. To go on, a step of the flow has to tap one of its buttons by name.")
}

// send hands an action to the backend with a time limit of its own, whatever becomes of the caller.
func (f *flowRun) send(command Command, timeout time.Duration) (Result, error) {
	ctx, cancel := context.WithTimeout(f.ctx, timeout)
	defer cancel()
	return f.act(ctx, command)
}

// wait looks until the screen passes the check.
func (f *flowRun) wait(check Check, timeout time.Duration, code, missed string) Response {
	private := false
	hold := expectQuiet
	if check.Gone {
		hold = settleQuiet
	}
	seen := f.look(sought{timeout: timeout, hold: hold, dialog: true, watch: true,
		old: func(before Result) bool {
			found, _ := check.find(before)
			return (len(found) > 0) != check.Gone
		},
		find: func(screen Result) ([]Element, bool) {
			var found []Element
			found, private = check.find(screen)
			if check.Gone {
				return nil, len(found) == 0 && cannotTell(screen, f.front) == ""
			}
			// Nothing is compared with a password field's value, but looking on is no use either.
			return found, len(found) > 0 || private
		}})
	switch {
	case seen.cancelled:
		return f.interrupted()
	case seen.ok && private:
		response := failure("password_field", "%q is or may be a password field, so its value can't be compared.", check.Label)
		response.Result = full(f.publish(seen.screen, f.last(), ""))
		return response
	case seen.ok:
		return Response{Result: f.publish(seen.screen, f.last(), "")}
	}
	if refusal := f.interrupted(); refusal.Failure != nil {
		return refusal
	}
	if missed == "" {
		missed = check.missed(seen.screen, f.front, timeout)
		if seen.had && seen.old {
			missed = fmt.Sprintf("the screen had this before the last action too, and within %s it was not certain that it shows the result. Wait longer, or for something that only the result has.", timeout)
		}
	}
	if !check.Gone && showsDialog(seen.screen) {
		missed += " A system dialog is in front."
	}
	return f.unmet(f.last(), seen.screen, seen.read, seen.err, code, missed)
}

// touch runs a step with a target: it looks for it, aims at it in the screen just read, and sends one action.
func (f *flowRun) touch(request Request) (Request, Response) {
	names := []string{request.Label}
	if request.Op == "taps" {
		names = names[:0]
		for _, word := range request.Targets {
			names = append(names, parseTapTarget(word).name)
		}
	}
	saved := request
	if request.Op != "taps" {
		// A label that isn't found could be part of a text, so the trail gets only the ref of one that is.
		saved.Label, saved.Contains, saved.Beside = "", false, ""
	}
	hold := expectQuiet
	if request.Contains || request.Beside != "" {
		// More rows of a list that is still filling can fit, so the target has to be the only one for longer.
		hold = settleQuiet
	}
	end := time.Now().Add(targetTimeout)
	// refused is why the last target that was found could not be touched.
	var refused Response
	for {
		seen := f.look(sought{timeout: time.Until(end), hold: hold,
			old:  func(before Result) bool { return f.wasThere(before, request, names) },
			find: func(screen Result) ([]Element, bool) { return f.targets(screen, request, names) }})
		switch {
		case seen.cancelled:
			return saved, f.interrupted()
		case seen.refusal.Failure != nil:
			response := seen.refusal
			if showsDialog(seen.screen) {
				switch {
				case request.Beside != "":
					response.Failure.Message += " --beside doesn't work for those."
				case request.Contains:
					response.Failure.Message += " --contains doesn't work for those."
				}
			}
			response.Result = full(f.publish(seen.screen, f.last(), ""))
			return saved, response
		case !seen.ok:
			if refusal := f.interrupted(); refusal.Failure != nil {
				return saved, refusal
			}
			if refused.Failure != nil {
				return saved, refused
			}
			return saved, f.notFound(request, names, seen)
		}
		f.publish(seen.screen, f.last(), "")
		f.observed.Printed, f.observed.After = f.view, nil
		if request.Expect != "" && hasVisibleLabel(f.screen, request.Expect) {
			response, _ := f.expectVisible(request)
			return saved, response
		}
		command, aimed, refusal, ok := f.aimed(request)
		if !ok {
			// Nothing was sent, so there is no harm in looking again until the time is up.
			refusal.Failure = &Failure{Code: "not_sent", Message: withoutRefs.Replace(refusal.Failure.Message)}
			saved, refused = aimed, refusal
			f.pause(f.ctx, changeWait)
			continue
		}
		before := f.screen
		acted, err := f.send(command, actionTimeout+TapsLength(command.Taps, command.Gap))
		if err != nil {
			return aimed, f.actionFailure(request.Op, err)
		}
		f.pending = &lastAction{before: before, known: true, at: time.Now(), inert: acted.Inert}
		if stopped := acted.TapsSent.StoppedAfter; stopped > 0 {
			return aimed, failure("taps_stopped", "the run stopped after %d of %s. %s", stopped, plural(len(command.Taps), "tap", "taps"), acted.Note)
		}
		if request.Expect != "" {
			response := f.wait(Check{Label: request.Expect}, expectTimeout, "expect_not_seen", fmt.Sprintf("it was sent, but %q did not appear.", request.Expect))
			response.Note = joinNotes(acted.Note, response.Note)
			return aimed, response
		}
		return aimed, Response{Result: Result{Note: acted.Note}}
	}
}

// aimed makes the command for a step whose target is on the published screen. It also returns the request
// with the target's ref. With ok false nothing may be sent.
func (f *flowRun) aimed(request Request) (command Command, saved Request, refusal Response, ok bool) {
	saved = request
	if request.Op == "taps" {
		return f.aimedTaps(request)
	}
	saved.Label, saved.Contains, saved.Beside = "", false, ""
	var element Element
	switch {
	case request.Op == "type" || request.Contains || request.Beside != "":
		found := matching(f.published, f.screen, request, request.Label)
		if len(found) != 1 {
			return command, saved, failure("not_sent", "%q is not the label of exactly one such control, so nothing was sent.", request.Label), false
		}
		element = found[0]
	default:
		finder := &tapFinder{Executor: f.Executor, ctx: f.ctx}
		if element, refusal, ok = finder.find(request.Label); !ok {
			return command, saved, refusal, false
		}
		if element.Ref == "" {
			// A key of a keyboard that isn't on the printed screen can only be sent as a run of taps.
			if request.Op == "hold" {
				return command, saved, failure("not_sent", "%q is a key of the keyboard, so nothing was sent. To hold it, write taps with a duration, such as Delete:800ms.", request.Label), false
			}
			return f.aimedTaps(Request{Op: "taps", Targets: []string{request.Label}, Gap: DefaultGap})
		}
	}
	saved.Ref = element.Ref
	if request.Op != "type" && showsDialog(f.screen) {
		found, refusal, ok := f.inDialog(f.ctx, []Element{element})
		if !ok {
			return command, saved, refusal, false
		}
		element = found[0]
	}
	x, y, cover, clear := aim(f.screen.Elements, element, aimMargins[f.screen.FrameUnit])
	if !clear {
		return command, saved, coveredFailure(f.screen, element, cover), false
	}
	command = Command{Op: request.Op, X: x, Y: y}
	if request.Op == "type" {
		command.Op, command.Text = "fill", request.Text
	}
	return command, saved, Response{}, true
}

func (f *flowRun) aimedTaps(request Request) (Command, Request, Response, bool) {
	taps, _, refusal, ok := f.prepareTaps(f.ctx, request)
	return Command{Op: "taps", Taps: taps, Gap: request.Gap, Untimed: true}, request, refusal, ok
}

func labelledFields(elements []Element, label string) []Element {
	var found []Element
	for _, element := range elements {
		if isField(element.Role) && element.Label == oneLine(label) {
			found = append(found, element)
		}
	}
	return found
}

func labelledControls(elements []Element, label string) []Element {
	var found []Element
	for _, element := range elements {
		if element.Label == oneLine(label) && (element.Blocks || !slices.Contains(untappable, element.Role)) {
			found = append(found, element)
		}
	}
	return found
}

// controlsWith returns the controls of a screen that have the text somewhere in their label. It leaves out
// password fields, the software keyboard and system dialogs, whose buttons have to be named in full.
func controlsWith(elements []Element, screen Result, text string) []Element {
	if showsDialog(screen) {
		return nil
	}
	isKey := onlyKeys(screen.Elements)
	check := Check{Label: text}
	var found []Element
	for _, element := range elements {
		control := element.Blocks || !slices.Contains(untappable, element.Role)
		if control && check.In(element.Label) && !isKey(element) && !isSecret(element, screen.Elements) {
			found = append(found, element)
		}
	}
	return found
}

// matching returns the elements of a screen that a step means by a name.
func matching(elements []Element, screen Result, request Request, name string) []Element {
	found := named(elements, screen, request, name)
	if request.Beside != "" {
		found = slices.DeleteFunc(found, func(element Element) bool { return len(besides(element, screen, request.Beside)) == 0 })
	}
	// What is only near the keyboard could be a key that isn't known. It makes another match uncertain,
	// and is no target itself.
	if request.Contains && len(found) == 1 && OnKeyboard(found[0], screen.Elements, screen.FrameUnit) {
		return nil
	}
	return found
}

// named returns what a step's name fits, whatever is beside it. A step with Beside never means a key or
// the button of a system dialog.
func named(elements []Element, screen Result, request Request, name string) []Element {
	var found []Element
	switch {
	case request.Op == "type":
		found = labelledFields(elements, name)
	case request.Contains:
		found = controlsWith(elements, screen, name)
	default:
		found = labelledControls(elements, name)
	}
	if request.Beside == "" {
		return found
	}
	if showsDialog(screen) {
		return nil
	}
	return slices.DeleteFunc(found, onlyKeys(screen.Elements))
}

// anyWith reports whether any label at all has the text in it, except what a password field holds.
func anyWith(elements, raw []Element, text string) bool {
	check := Check{Label: text}
	return slices.ContainsFunc(elements, func(element Element) bool { return check.In(element.Label) && hasName(element, raw) })
}

// hasUnprintedKeys reports whether a keyboard is up whose keys the backend leaves out of its screens.
func (f *flowRun) hasUnprintedKeys(screen Result) bool {
	_, separate := f.Backend.(KeyReader)
	_, up := gestureLimit(screen)
	return separate && up
}

// wasThere reports whether anything on the screen had one of the labels, or could be a key with it.
func (f *flowRun) wasThere(before Result, request Request, names []string) bool {
	if request.Contains {
		return anyWith(before.Elements, before.Elements, request.Label)
	}
	return slices.ContainsFunc(names, func(name string) bool {
		shown := slices.ContainsFunc(before.Elements, func(element Element) bool { return oneLine(element.Label) == oneLine(name) })
		return shown || f.hasUnprintedKeys(before)
	})
}

// targets finds the elements of a step that are ready to be touched, each followed by the point to touch.
// It is false until every name has exactly one, not covered. A key that isn't on the screen is left to aimed.
func (f *flowRun) targets(screen Result, request Request, names []string) ([]Element, bool) {
	elements := compact(screen.Elements)
	var found []Element
	for _, name := range names {
		same := matching(elements, screen, request, name)
		if len(same) == 0 && request.Op != "type" && !request.Contains && request.Beside == "" && f.hasUnprintedKeys(screen) && !showsDialog(screen) {
			continue
		}
		if len(same) != 1 {
			return nil, false
		}
		x, y, _, clear := aim(screen.Elements, same[0], aimMargins[screen.FrameUnit])
		if !clear {
			return nil, false
		}
		found = append(found, same[0], Element{X: x, Y: y})
		if request.Beside != "" {
			// The text has to hold still too, or a row that moves past could lend it.
			found = append(found, besides(same[0], screen, request.Beside)...)
		}
	}
	return found, true
}

// withoutRefs takes advice about refs out of a refusal, because a flow has none.
var withoutRefs = strings.NewReplacer(
	" To tap the control, use its ref.", " To tap the control, close the keyboard first with hide-keyboard.",
	" Use the ref of the one you want.", "",
	" To tap it anyway, use its ref.", "",
	" Run see for the current refs and labels.", "",
	" Run see for the screen.", "",
	" Run see.", "",
	", then use its new ref", "",
	"the last printed screen", "the screen",
)

// notFound says why a step's target could not be touched, with the last screen.
func (f *flowRun) notFound(request Request, names []string, seen sight) Response {
	if !seen.read {
		return f.unmet(f.last(), seen.screen, false, seen.err, "not_sent", "the screen could not be read, so nothing was sent.")
	}
	shown := full(f.publish(seen.screen, f.last(), ""))
	response := failure("not_sent", "its target did not hold still, or the last action's result did not show, within %s, so nothing was sent.", targetTimeout)
	for _, name := range names {
		same := matching(f.published, f.screen, request, name)
		onScreen := slices.ContainsFunc(f.published, func(element Element) bool { return element.Label == oneLine(name) })
		var why string
		switch {
		case len(same) > 1:
			why = severalNamed(request, name, same, f.screen)
		case len(same) == 1:
			_, _, cover, clear := aim(f.screen.Elements, same[0], aimMargins[f.screen.FrameUnit])
			if clear {
				continue
			}
			same[0].Ref = quoted(same[0].Label)
			why = coveredFailure(f.screen, same[0], cover).Failure.Message
		case request.Beside != "" && len(named(f.published, f.screen, request, name)) > 0:
			why = noneBeside(request, name, named(f.published, f.screen, request, name), f.screen)
		case request.Contains && anyWith(f.published, f.screen.Elements, name):
			why = fmt.Sprintf("%q is on the screen, but not in the label of a control that --contains can use, so nothing was sent. It leaves out plain text, password fields, the keyboard and system dialogs.", name)
		case request.Contains:
			why = fmt.Sprintf("no control with %q in its label appeared within %s, so nothing was sent.", name, targetTimeout)
		case onScreen && request.Op == "type":
			why = fmt.Sprintf("%q is on the screen, but not as a text field, so nothing was sent.", name)
		case onScreen:
			why = fmt.Sprintf("%q is on the screen, but not as a control, so nothing was sent.", name)
		default:
			why = fmt.Sprintf("%q did not appear within %s, so nothing was sent.", name, targetTimeout)
		}
		response = failure("not_sent", "%s", withoutRefs.Replace(why))
		break
	}
	response.Result = shown
	return response
}

// sought is what a step looks for.
type sought struct {
	timeout time.Duration
	// hold is how long what find returns has to stay the same.
	hold time.Duration
	// find returns what the step is about and whether the screen has it.
	find func(Result) ([]Element, bool)
	// old reports whether the screen from before the last action had it too.
	old func(Result) bool
	// dialog is set for a step that goes on while a system dialog it doesn't name is in front, and watch for
	// one that only looks, which takes something that never stops changing after expectCap.
	dialog, watch bool
	// whole is set when the step is about the whole screen, and loose when any change counts as the result.
	whole, loose bool
}

// sight is how looking ended.
type sight struct {
	screen   Result
	read, ok bool
	// had is set when the last read had what was sought, and old when the screen before the last action did.
	had, old  bool
	cancelled bool
	refusal   Response
	err       error
}

// settled looks until the whole screen has settled after the last action, or for settleTimeout. strict asks
// for more than any change on the screen. After an open, a blank screen can be an app that reloads, so
// it is looked at for longer.
func (f *flowRun) settled(strict bool) sight {
	want := sought{timeout: settleTimeout, dialog: true, whole: true, loose: !strict,
		old:  func(Result) bool { return true },
		find: func(Result) ([]Element, bool) { return nil, true }}
	pending := f.pending
	if pending == nil || pending.opened == "" {
		return f.look(want)
	}
	blank, reloads := f.blankWait(pending.opened)
	want.timeout = max(settleTimeout, blank-time.Since(pending.at))
	shown := false
	var blankSince time.Time
	want.find = func(screen Result) ([]Element, bool) {
		if screen.Foreign || !isBlank(screen) {
			shown, blankSince = true, time.Time{}
			return nil, !pending.reloaded || appIsUp(screen) || time.Since(pending.at) >= blank
		}
		if !shown && pending.known && wasBlank(pending.before, screen) {
			return nil, true
		}
		if blankSince.IsZero() {
			blankSince = time.Now()
		}
		pending.reloaded = pending.reloaded || reloads && time.Since(blankSince) >= bareQuiet
		return nil, time.Since(pending.at) >= blank
	}
	return f.look(want)
}

// look reads the screen until it has what is sought and that can't be from before the last action.
func (f *flowRun) look(want sought) sight {
	var seen sight
	end := time.Now().Add(want.timeout)
	if f.deadline.Before(end) {
		end = f.deadline
	}
	seen.old = f.pending != nil && (!f.pending.known || want.old(f.pending.before))
	var found []Element
	var sameSince, heldSince, firstFound, awaySince time.Time
	_, watcher := f.Backend.(Watcher)
	had := false
	defer func() { f.noteSameScreen(seen) }()
	for {
		if f.stop.Err() != nil {
			seen.cancelled = true
			return seen
		}
		if !time.Now().Before(end) {
			return seen
		}
		// A quick read can catch an animation halfway, so the one that decides is never quick.
		quick := watcher && !had
		readStart := time.Now()
		ctx, cancel := context.WithDeadline(f.ctx, end)
		screen, err := f.Backend.Call(ctx, Command{Op: "snapshot", Quick: quick, Idle: true})
		cancel()
		readEnd := time.Now()
		if err != nil {
			seen.err = err
			had, sameSince, heldSince, firstFound = false, time.Time{}, time.Time{}, time.Time{}
			appGone := want.whole && errors.Is(err, ErrNotSent) && (f.pending == nil || readEnd.Sub(f.pending.at) >= unchangedWait)
			if errors.Is(err, ErrBackendStopped) || appGone {
				return seen
			}
		} else {
			if sameSince.IsZero() || !sameElements(screen.Elements, seen.screen.Elements) {
				sameSince = readEnd
			}
			seen.screen, seen.read = screen, true
			if f.pending != nil && f.pending.known && !sameElements(screen.Elements, f.pending.before.Elements) {
				f.pending.reacted = true
			}
			still := readStart.Sub(sameSince)
			now, has := want.find(screen)
			dialog := showsDialog(screen)
			has = has && (want.watch || want.whole || !screen.Foreign)
			switch {
			case !has:
				heldSince, firstFound = time.Time{}, time.Time{}
			case !had || !sameElements(now, found):
				heldSince = readEnd
				if !had {
					firstFound = readEnd
				}
			}
			found, had = now, has
			seen.had = has
			held := has && readStart.Sub(heldSince) >= want.hold && (!want.whole || still >= settleQuiet || f.pending == nil)
			if want.watch && has && readStart.Sub(firstFound) >= expectCap {
				held = true
			}
			if dialog && !want.watch {
				held = held && still >= dialogQuiet
			}
			if held && !quick && f.isResult(screen, seen.old, still, readStart, want.loose) {
				seen.ok = true
				return seen
			}
			if dialog && !has && !want.dialog && still >= dialogQuiet && f.dialogStays(readStart) {
				seen.refusal = dialogInFront()
				return seen
			}
		}
		if away := err != nil && errors.Is(err, ErrNotSent) || err == nil && seen.screen.Foreign; !away {
			awaySince = time.Time{}
		} else if awaySince.IsZero() {
			awaySince = readEnd
		} else if !want.watch && !want.whole && readStart.Sub(awaySince) >= f.awayLimit() {
			seen.refusal = failure("not_sent", "another app is in front, so nothing was sent.")
			if err != nil {
				seen.refusal = failure("not_sent", "%v", err)
			}
			return seen
		}
		f.pause(f.ctx, f.nextLook(want, had, heldSince, sameSince))
	}
}

// noteSameScreen says on the line of a link's step that the screen didn't change, once a later step or the
// end of the flow has looked and still saw the old one.
func (f *flowRun) noteSameScreen(seen sight) {
	pending := f.pending
	if seen.cancelled || !seen.read || pending == nil || pending.opened == "" || !pending.known || pending.reacted || isBlank(seen.screen) {
		return
	}
	if _, link := Scheme(pending.opened); !link || pending.step >= len(f.report.Steps) {
		return
	}
	step := &f.report.Steps[pending.step]
	if !strings.Contains(step.Note, sameNote) {
		step.Note = joinNotes(step.Note, sameNote)
	}
}

// nextLook is how long to wait before the next read, unless the screen changes first.
func (f *flowRun) nextLook(want sought, had bool, heldSince, sameSince time.Time) time.Duration {
	if !had {
		return changeWait
	}
	left := want.hold - time.Since(heldSince)
	if left <= 0 {
		left = settleQuiet - time.Since(sameSince)
	}
	if left <= 0 {
		return changeWait
	}
	return left
}

// awayLimit is how long another app may be in front before a step gives up. A link can take a while to
// bring its app up.
func (f *flowRun) awayLimit() time.Duration {
	if f.front == "" && f.pending != nil {
		return targetTimeout
	}
	return unchangedWait
}

// dialogStays reports whether a dialog is not just the one the last action closed.
func (f *flowRun) dialogStays(now time.Time) bool {
	return f.pending == nil || !showsDialog(f.pending.before) || now.Sub(f.pending.at) >= unchangedWait
}

// isResult reports whether what was found on the screen can be taken for the last action's result, and not
// for something from before it that is still there. still is how long the whole screen has read the same.
//
// What the screen before the action didn't have is new. It counts at once if most of that screen is gone, and
// else once the screen has settled. What that screen had too may be the old one, on a slow app or on the
// outgoing half of a transition. It counts once the screen has settled and either most of the old one is
// gone or, if anything changed at all, the app has had unchangedWait to react. A screen that reads just as it
// did says that the app hasn't reacted yet, so it counts only after settleTimeout.
func (f *flowRun) isResult(screen Result, old bool, still time.Duration, now time.Time, loose bool) bool {
	if f.pending == nil {
		return true
	}
	since := now.Sub(f.pending.at)
	// A screen that never stops changing, such as one with a clock, can't settle.
	if since >= settleTimeout {
		return true
	}
	left := f.pending.known && mostlyGone(f.pending.before, screen)
	if !old && left {
		return true
	}
	if still < settleQuiet {
		return false
	}
	changed := f.pending.known && !sameElements(screen.Elements, f.pending.before.Elements)
	if !old || left || changed && (loose || f.pending.gesture) {
		return true
	}
	unreacted := f.pending.known && !changed && !f.pending.inert && !loose
	return since >= unchangedWait && !unreacted
}

// mostlyGone reports whether at most half of what the old screen named is on the new one, wherever it is.
func mostlyGone(old, now Result) bool {
	type name struct{ role, label, id string }
	names := func(screen Result) map[name]int {
		counts := map[name]int{}
		for _, element := range compact(withoutKeys(screen.Elements)) {
			if element.Label != "" || element.ID != "" {
				counts[name{element.Role, element.Label, element.ID}]++
			}
		}
		return counts
	}
	all, left := 0, 0
	shown := names(now)
	for named, count := range names(old) {
		all += count
		left += min(count, shown[named])
	}
	return all > 0 && left*2 <= all
}
