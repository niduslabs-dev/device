package protocol

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	actionTimeout   = 10 * time.Second
	snapshotTimeout = 15 * time.Second
	OpenTimeout     = 60 * time.Second
	// CallLimit is how long a caller waits for the answer to one call, except a flow.
	CallLimit = OpenTimeout + 30*time.Second
	// RecoverLimit is the most that a Recoverer may take of that. A see still fits after it.
	RecoverLimit = 60 * time.Second
	// callMargin is left for getting the answer to the caller.
	callMargin    = 5 * time.Second
	expectTimeout = 10 * time.Second
	settleTimeout = 5 * time.Second
	DefaultWait   = 10 * time.Second
	// MaxWait leaves room to answer before the session's own response timeout.
	MaxWait = 60 * time.Second
	// pollInterval is the pause between reads of a backend that cannot say when its screen changes.
	pollInterval = 30 * time.Millisecond
	// changeWait is the longest a backend that can say when its screen changes waits between reads.
	changeWait = 100 * time.Millisecond
	// settleQuiet is how long a screen must read the same to count as settled.
	settleQuiet = 150 * time.Millisecond
	// loadTimeout is how long open and relaunch wait for the app's own screen before printing what
	// is there.
	loadTimeout = 15 * time.Second
	// LaunchQuiet is how long the first screen of an app that was just started must hold still.
	LaunchQuiet = 600 * time.Millisecond
	// launcherWait is how long Expo's development launcher may show in an app that was just started
	// before it is printed. It usually makes way for the app within 3 s, on a busy Mac in 5 to 10.
	launcherWait = 10 * time.Second
	// bareQuiet is how long the screen of an app that was already running must hold still to be
	// printed when it has no controls.
	bareQuiet = 1500 * time.Millisecond
	// blankAppWait is how long an app that was already running may show nothing readable after an open
	// by its name, which only brings it to the front. A link can make an app reload, so it gets loadTimeout.
	blankAppWait = 3 * time.Second
	// unchangedWait is how long a screen must look like it did before an action to count as settled.
	unchangedWait = time.Second
	// dialogQuiet is how long a system dialog must read the same before it is printed or touched. A
	// dialog slides and grows into place, and until it has, its buttons are somewhere else.
	dialogQuiet = 400 * time.Millisecond
	dialogCap   = 3 * time.Second
	// inertWait replaces unchangedWait after an action that had nothing to react to it.
	inertWait = 200 * time.Millisecond
	// A screen with the expected label is returned once the label has held still for expectQuiet,
	// or once the label has been there for expectCap.
	expectQuiet = 50 * time.Millisecond
	expectCap   = 700 * time.Millisecond
)

var (
	ErrUnsupported    = errors.New("not supported yet")
	ErrNotSent        = errors.New("nothing was sent")
	ErrBackendStopped = errors.New("end this session with done and reserve again")
	// ErrNotTyped is for a field that was given the focus and then no text. The app may have reacted to
	// the focus, so something was sent.
	ErrNotTyped = errors.New("nothing was typed")
	// ErrStoppedDuringAction is for a backend that stopped after an action was handed to it, so the
	// outcome is unknown and this session can't read the screen to find out.
	ErrStoppedDuringAction = errors.New("end this session with done and reserve again")

	errNoAnswer = errors.New("the app gave no answer in time")
)

// NotTyped is the failure code for ErrNotTyped.
const NotTyped = "not_typed"

type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Request is one call from the CLI to a session's runner.
type Request struct {
	Op        string `json:"op"`
	App       string `json:"app,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Expect    string `json:"expect,omitempty"`
	Text      string `json:"text,omitempty"`
	Direction string `json:"direction,omitempty"`
	Path      string `json:"path,omitempty"`
	Label     string `json:"label,omitempty"`
	// Timeout is how long a wait lasts.
	Timeout time.Duration `json:"timeout,omitempty"`
	// Last is how far back logs go.
	Last time.Duration `json:"last,omitempty"`
	// Filter keeps the React components with this in their name, and Port is Metro's.
	Filter string `json:"filter,omitempty"`
	Port   int    `json:"port,omitempty"`
	// Frames asks a tap to measure the app's frames after it.
	Frames bool `json:"frames,omitempty"`
	// Trace is where a tap saves a trace of itself on this computer.
	Trace string `json:"trace,omitempty"`
	// Setting is the device setting to change, and Value what to change it to.
	Setting string `json:"setting,omitempty"`
	Value   string `json:"value,omitempty"`
	// Targets are what a run of taps touches, in order: refs or labels, each with an optional suffix.
	// Gap is the time from the start of one tap to the start of the next.
	Targets []string      `json:"targets,omitempty"`
	Gap     time.Duration `json:"gap,omitempty"`
	// Contains, Gone and HasValue are the options of a wait's Check. They are fields of their own because
	// a runner that doesn't know them must refuse the request: one that knows only Value would ignore it.
	Contains bool   `json:"contains,omitempty"`
	Gone     bool   `json:"gone,omitempty"`
	HasValue string `json:"has_value,omitempty"`
	// Beside is a text in the row of the control that a tap, hold or type in a flow is for.
	Beside string `json:"beside,omitempty"`
	// Link says that the App of a relaunch is a link for the opened app. It is a field of its own so
	// that a runner that doesn't know it refuses the request, and a flow with it, before anything is sent.
	Link bool `json:"link,omitempty"`
	// Steps are the lines of a flow, for run.
	Steps []FlowStep `json:"steps,omitempty"`
}

// onRef reports whether the request is about elements of the last printed screen.
func (r Request) onRef() bool { return r.Ref != "" || r.Op == "taps" }

// measured reports whether the backend is to leave the app alone for a while after the tap.
func (r Request) measured() bool { return r.Frames || r.Trace != "" }

// noKeyboard is what a backend says, as ErrNotSent, when hide-keyboard finds no keyboard up.
const noKeyboard = "no keyboard is up"

// Command is one operation for a backend: open, relaunch, stop, tap, taps, hold, fill, scroll, swipe, back, hide-keyboard, set,
// snapshot, screenshot, logs, perf, react, record-start or record-stop. A swipe or scroll with no points goes across the middle of the screen.
// Its direction is the finger's, so a swipe up moves the content like a scroll down.
// Its errors mean the outcome is unknown unless they wrap ErrNotSent, ErrNotTyped, ErrUnsupported or
// ErrBackendStopped.
// ErrStoppedDuringAction is an unknown outcome too.
type Command struct {
	Op string `json:"op"`
	// Quick asks a snapshot to read at once, without waiting for the screen to go quiet, and to change
	// nothing on it: an action aimed at the printed screen may follow.
	Quick bool `json:"quick,omitempty"`
	// Idle asks a snapshot to read again if the app turns out to be animating, once it has stopped.
	// It is for reads that follow an action.
	Idle      bool   `json:"idle,omitempty"`
	App       string `json:"app,omitempty"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	X2        int    `json:"x2,omitempty"`
	Y2        int    `json:"y2,omitempty"`
	Text      string `json:"text,omitempty"`
	Direction string `json:"direction,omitempty"`
	Path      string `json:"path,omitempty"`
	// Last is how far back logs go.
	Last time.Duration `json:"last,omitempty"`
	// Filter keeps the React components with this in their name, and Port is Metro's.
	Filter string `json:"filter,omitempty"`
	Port   int    `json:"port,omitempty"`
	// Frames asks a tap to leave the app alone for a while after the touch and then report how long
	// its frames took. A failure to measure is in the result's Frames, because the tap was sent.
	Frames bool `json:"-"`
	// Trace asks a tap to record a trace around itself and save it at this path. A trace that is
	// not saved is in the result's Trace.
	Trace string `json:"-"`
	// Setting is a device setting for set to change, and Value one of its SettingValues.
	Setting string `json:"-"`
	Value   string `json:"-"`
	// Taps is a run of taps to send with no read in between, and Gap the time from the start of one to
	// the start of the next. The result's TapsSent says how it went.
	Taps []TapPoint    `json:"-"`
	Gap  time.Duration `json:"-"`
	// Untimed says that nobody will ask when the taps of a run went down.
	Untimed bool `json:"-"`
}

type Element struct {
	Ref   string `json:"ref,omitempty"`
	Role  string `json:"role"`
	Label string `json:"label"`
	Value string `json:"value,omitempty"`
	// Selected is set on the chosen one of several, such as a checked row or the open tab. A tab
	// also says "selected" as its Value, which is all a runner older than this field sends.
	Selected bool `json:"selected,omitempty"`
	// Detail tells apart elements that would otherwise print the same line.
	Detail string `json:"detail,omitempty"`
	ID     string `json:"id,omitempty"`
	// Key is set on what belongs to the software keyboard: KeyAction for a key that acts, such as return
	// or delete, and KeyPlain for the others, which are not printed one by one.
	Key    string `json:"key,omitempty"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Order is the element's place in paint order and End the last place inside it. Blocks is set
	// on elements that take a touch. Backends fill them in and published elements leave them out.
	Order  int  `json:"order,omitempty"`
	End    int  `json:"end,omitempty"`
	Blocks bool `json:"blocks,omitempty"`
	// Secret is set by a backend on a password field, and on a field it can't tell from one. iOS says
	// it with the role instead.
	Secret bool `json:"-"`
	// Hidden is what hidePrivate took out of the element, because it is or may be a password. Only the
	// trail's filter reads it, to leave out repeats of it.
	Hidden HiddenText `json:"-"`
	// Seen is set by a backend on an element that a list around it hides in part or whole. The frame
	// above stays whole, because refs and rows are matched by it and a cut one would change size
	// with each scroll. Touches go by Seen, and published elements have it as their frame.
	Seen Seen `json:"seen,omitzero"`
}

// Seen is the part of an element that shows inside the lists around it, and Cut the sides where they
// hide the rest: top, bottom, left and right, joined by commas. Its size is 0 if nothing shows.
type Seen struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Cut    string `json:"cut"`
}

type Result struct {
	Elements  []Element `json:"elements,omitempty"`
	FrameUnit string    `json:"frame_unit,omitempty"`
	// Keyboard is what the software keyboard shows, such as letters or numbers, and empty when none is
	// up. A runner older than this field never sets it.
	Keyboard string `json:"keyboard,omitempty"`
	// Changes is set when the screen is the last printed one with something changed. Without it the
	// screen is to be printed in full. Note is a line to print above the screen.
	Changes *Changes `json:"changes,omitempty"`
	Note    string   `json:"note,omitempty"`
	Path    string   `json:"path,omitempty"`
	// Text is an answer that is not a screen, such as logs.
	Text string `json:"text,omitempty"`
	// Components is a React tree, and Omitted how many more components there were.
	Components []Component `json:"components,omitempty"`
	Omitted    int         `json:"omitted,omitempty"`
	// Frames is how long the app's frames took after a tap that asked for it.
	Frames *Frames `json:"frames,omitempty"`
	// Trace is the trace of a tap that asked for one.
	Trace *Trace `json:"trace,omitempty"`
	// Taps is the report of a run of taps, made from the TapsSent that a backend returned.
	Taps     *TapRun  `json:"taps,omitempty"`
	TapsSent TapsSent `json:"-"`
	// Flow is the report of a run of a flow.
	Flow *Flow `json:"flow,omitempty"`
	// Inert is set by an action that had nothing to react to it, so an unchanged screen is expected.
	Inert bool `json:"-"`
	// Foreign is set by a snapshot that shows another app than the one opened.
	Foreign bool `json:"-"`
	// App and Window name the app and the window a snapshot was read from, where the backend knows.
	App    string `json:"-"`
	Window string `json:"-"`
	// Height is the height of the screen a snapshot was read from, where the backend knows it.
	Height int `json:"-"`
	// Launch is set by open and relaunch when they started the app, to how long its first screen
	// must hold still before it counts as the app's UI.
	Launch time.Duration `json:"-"`
}

// Response is the answer to a Request. A failure can come with the screen as it was last read.
type Response struct {
	Result
	Failure *Failure `json:"error,omitempty"`
}

type Backend interface {
	Call(context.Context, Command) (Result, error)
	Close() error
}

// Parker is a Backend that can be kept running between one session and the next.
type Parker interface {
	Backend
	// Park ends what the last session left running, forgets its state and checks that the backend
	// still answers. On an error the backend must be closed.
	Park(context.Context) error
	// Stopped is closed once the backend has stopped by itself.
	Stopped() <-chan struct{}
}

// Recoverer is a Backend that can go on after an action or a read that it gave no answer to in time.
type Recoverer interface {
	// Recover makes sure that nothing of the earlier request can still happen before op is run. The note
	// says what became of it. It does nothing when no answer is missing. It keeps to the deadline of ctx.
	Recover(ctx context.Context, op string) (note string, err error)
}

// Watcher is a Backend that knows when its screen changes.
type Watcher interface {
	// WaitChange returns once the screen may have changed since the last snapshot began, or after limit.
	WaitChange(ctx context.Context, limit time.Duration)
}

// KeyReader is a Backend that leaves the software keyboard's keys out of its snapshots.
type KeyReader interface {
	// Keys reads the keyboard as it is now. An error that wraps ErrNoKeyboard means that none is up. It
	// sends nothing.
	Keys(context.Context) (Keyboard, error)
}

// Keyboard is the software keyboard as a KeyReader reads it.
type Keyboard struct {
	// Keys are the labelled keys that can be touched.
	Keys []Element
	// Editable is set while a text field has the focus, and Letters if that field takes letters.
	Editable, Letters bool
}

// ErrNoKeyboard is what a KeyReader returns when no software keyboard is up.
var ErrNoKeyboard = errors.New(noKeyboard)

func DecodeRequest(reader io.Reader) (Request, error) {
	var request Request
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return Request{}, errors.New("invalid JSON request")
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Request{}, errors.New("send exactly one JSON request")
	}
	return request, request.Validate()
}

var urlScheme = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]*):`)

// NoAppForLink is why a relaunch with a link is refused when the session has no app.
const NoAppForLink = "open an app first. A relaunch with a link restarts the app opened in this session."

// Scheme returns the scheme of an open argument that is a URL, in lower case. Bundle ids and
// package names have none.
func Scheme(target string) (string, bool) {
	match := urlScheme.FindStringSubmatch(target)
	if match == nil {
		return "", false
	}
	return strings.ToLower(match[1]), true
}

func (r Request) Validate() error {
	switch r.Op {
	case "open":
		if strings.TrimSpace(r.App) == "" {
			return errors.New("open requires an app identifier")
		}
	case "tap", "type", "hold":
		if r.Ref == "" {
			return fmt.Errorf("%s requires a ref", r.Op)
		}
	case "taps":
		if err := validateTaps(r.Targets, r.Gap); err != nil {
			return err
		}
	case "scroll":
		if r.Direction != "up" && r.Direction != "down" {
			return errors.New("scroll takes up or down")
		}
	case "swipe":
		if !slices.Contains([]string{"left", "right", "up", "down"}, r.Direction) {
			return errors.New("swipe takes left, right, up or down")
		}
	case "shot":
		if strings.TrimSpace(r.Path) == "" {
			return errors.New("shot requires a path")
		}
	case "wait":
		if err := r.Check().validate(); err != nil {
			return err
		}
		if r.Timeout <= 0 || r.Timeout > MaxWait {
			return fmt.Errorf("wait takes a timeout of up to %s", MaxWait)
		}
	case "logs":
		if r.Last <= 0 || r.Last > MaxLogs {
			return fmt.Errorf("logs go back up to %s", MaxLogs)
		}
	case "react":
		if r.Port < 1 || r.Port > 65535 {
			return errors.New("react needs Metro's port")
		}
	case "record-start":
		if strings.TrimSpace(r.Path) == "" {
			return errors.New("record start requires a path")
		}
	case "install":
		if strings.TrimSpace(r.Path) == "" {
			return errors.New("install requires a path")
		}
	case "set":
		if err := validateSetting(r.Setting, r.Value); err != nil {
			return err
		}
	case "run":
		if err := validateFlow(r.Steps); err != nil {
			return err
		}
	case "see", "back", "home", "hide-keyboard", "relaunch", "stop", "record-stop", "perf":
	default:
		return fmt.Errorf("unknown operation %q", r.Op)
	}
	if _, link := Scheme(r.App); r.Link != (r.Op == "relaunch" && link) {
		return errors.New("link goes with a relaunch that has a link, and only with that")
	}
	if r.Op != "run" && len(r.Steps) > 0 {
		return errors.New("steps are only supported for run")
	}
	if r.Op != "wait" && (r.Contains || r.Gone || r.HasValue != "") {
		return errors.New("--gone, --contains and --value are only supported for wait, and --contains also for tap and hold in a flow")
	}
	if r.Beside != "" {
		return errors.New("--beside is only supported for tap, hold and type in a flow")
	}
	if r.Expect != "" && r.Op != "tap" && r.Op != "taps" {
		return errors.New("--expect is only supported for tap and taps")
	}
	if r.Frames && r.Op != "tap" {
		return errors.New("--frames is only supported for tap")
	}
	if r.Trace != "" && r.Op != "tap" {
		return errors.New("--trace is only supported for tap")
	}
	return nil
}

func (e Element) hasVisibleRect() bool {
	return e.X >= 0 && e.Y >= 0 && e.Width > 0 && e.Height > 0 &&
		e.X <= math.MaxInt-e.Width && e.Y <= math.MaxInt-e.Height
}

func visibleLabels(result Result, label string) []Element {
	var found []Element
	for _, element := range result.Elements {
		if element.Label == label && element.hasVisibleRect() {
			found = append(found, element)
		}
	}
	return found
}

func hasVisibleLabel(result Result, label string) bool {
	return len(visibleLabels(result, label)) > 0
}

// Executor runs requests against a backend and owns the refs of the last published screen.
// Calls must be serialized.
type Executor struct {
	Backend Backend
	// screen is the last published screen as the backend read it, and published the elements shown with refs.
	screen    Result
	published []Element
	lastRef   int
	// Observe makes Execute keep what Observed returns.
	Observe  bool
	observed Observed
	// view is the last published screen as it was printed. inDialog can replace screen by a newer one.
	view *View
	// OnStep gets each step of a flow once it is done, in place of an answer of its own.
	OnStep func(StepDone)
	// inFlow is set while a flow runs. Its targets are labels only, never refs.
	inFlow bool
	// loadLimit replaces loadTimeout in tests, and launcherLimit launcherWait.
	loadLimit, launcherLimit time.Duration
	// callLimit replaces CallLimit in tests, and quickRecovery the one second below.
	callLimit, quickRecovery time.Duration
}

// printed is a published screen: as the backend read it, and the elements shown with refs.
type printed struct {
	screen   Result
	elements []Element
}

// publish gives the useful elements of a screen their refs. An element that is certainly one of the
// previous printed screen keeps its ref and every other one gets a new number, so a ref number is
// never reused in a session. The result says what changed since previous, if it is the same screen.
func (e *Executor) publish(screen Result, previous printed, scrolled string) Result {
	elements := compact(screen.Elements)
	markKeys(elements, screen.Elements)
	addDetails(elements, withoutKeys(screen.Elements))
	matched := matchElements(previous.elements, previous.screen.Elements, elements, screen.Elements, scrolled)
	for index, from := range matched {
		if from >= 0 {
			elements[index].Ref = previous.elements[from].Ref
			continue
		}
		e.lastRef++
		elements[index].Ref = fmt.Sprintf("e%d", e.lastRef)
	}
	e.screen, e.published = screen, elements
	e.view = viewOf(screen, elements)
	e.observed.After = e.view
	shown := make([]Element, len(elements))
	for index, element := range elements {
		shown[index] = element.visible()
	}
	result := Result{Elements: shown, FrameUnit: screen.FrameUnit, Keyboard: keyboardShown(screen.Elements)}
	if dialogLabel(previous.elements) != "" && dialogLabel(elements) == "" {
		result.Note = "The system dialog is gone."
	}
	switch {
	case len(previous.elements) > 0 && len(matched) > 0 && !newScreen(matched, previous.elements, elements),
		previous.screen.Elements != nil && len(previous.elements) == 0 && len(elements) == 0:
		result.Changes = changesBetween(previous.elements, elements, matched)
		if was := keyboardShown(previous.screen.Elements); was != result.Keyboard {
			result.Changes.Keyboard = cmp.Or(result.Keyboard, KeyboardClosed)
		}
	}
	return result
}

// full is a published screen that is to be printed whole.
func full(result Result) Result {
	result.Changes = nil
	return result
}

func (e *Executor) forget() { e.screen, e.published, e.view = Result{}, nil, nil }

func (e *Executor) last() printed { return printed{screen: e.screen, elements: e.published} }

func (e *Executor) resolve(ref string) (Element, bool) {
	for _, element := range e.published {
		if element.Ref == ref {
			return element, true
		}
	}
	return Element{}, false
}

func failure(code, format string, args ...any) Response {
	return Response{Failure: &Failure{Code: code, Message: fmt.Sprintf(format, args...)}}
}

// Execute runs one request, after the backend has recovered from an earlier one if it has to.
func (e *Executor) Execute(ctx context.Context, request Request) Response {
	e.observed = Observed{Printed: e.view}
	note, started := "", time.Now()
	if recoverer, ok := e.Backend.(Recoverer); ok && e.needsApp(request) {
		recoverCtx, cancel := context.WithTimeout(ctx, RecoverLimit)
		var err error
		note, err = recoverer.Recover(recoverCtx, request.Op)
		cancel()
		if err != nil {
			e.forget()
			if request.Op != "see" && request.Op != "wait" {
				err = fmt.Errorf("%w.\nNothing was sent for this %s", err, request.Op)
			}
			return readFailure(err)
		}
		if took := time.Since(started); took > cmp.Or(e.quickRecovery, time.Second) && took+longest(request) > cmp.Or(e.callLimit, CallLimit)-callMargin {
			e.forget()
			return failure("not_sent", "%s", joinNotes(note, fmt.Sprintf("The app was slow to answer an earlier step. That took %d s and leaves too little time for this %s, so nothing was sent for it. Run see, then try again.", int(took.Seconds()), request.Op)))
		}
	}
	response := e.execute(ctx, request)
	if response.Failure != nil {
		// A failure is often printed without its note.
		response.Failure.Message = joinNotes(note, response.Failure.Message)
		return response
	}
	response.Note = joinNotes(note, response.Note)
	return response
}

// longest is the longest that a request can take after a recovery.
func longest(request Request) time.Duration {
	switch request.Op {
	case "see":
		return snapshotTimeout + dialogCap
	case "wait":
		return request.Timeout + dialogCap
	case "stop":
		return actionTimeout
	case "open", "relaunch":
		if _, link := Scheme(request.App); link {
			return actionTimeout + OpenTimeout + loadTimeout
		}
		return OpenTimeout + loadTimeout
	case "run":
		// A flow has its own limit, which has no room for a recovery that took long.
		return OpenTimeout + loadTimeout
	}
	run := time.Duration(0)
	if request.Op == "taps" {
		run = MaxTapsLength
	}
	// A read before the action, a dialog that has to hold still, the action, and the screen after it.
	return 2*actionTimeout + dialogCap + actionTimeout + expectTimeout + dialogCap + run
}

// needsApp reports whether a request reads the app or does something to it. A ref is refused without
// that when no screen is known.
func (e *Executor) needsApp(request Request) bool {
	switch request.Op {
	case "shot", "logs", "perf", "react", "set", "install", "record-start", "record-stop":
		return false
	}
	return !request.onRef() || len(e.published) > 0
}

func (e *Executor) execute(ctx context.Context, request Request) Response {
	command := Command{Op: request.Op, App: request.App, Text: request.Text, Direction: request.Direction, Path: request.Path, Frames: request.Frames, Trace: request.Trace}
	// gestureRef is the element a swipe starts on, if it has one.
	var gestureRef Element
	// tapped is the element of each tap of a run.
	var tapped []Element
	switch request.Op {
	case "run":
		return e.run(ctx, request)
	case "see":
		previous := e.last()
		e.forget()
		readCtx, cancel := context.WithTimeout(ctx, snapshotTimeout)
		defer cancel()
		screen, err := e.call(readCtx, Command{Op: "snapshot"})
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: full(e.publish(e.holdStill(ctx, screen), previous, ""))}
	case "wait":
		previous := e.last()
		e.forget()
		check := request.Check()
		if check.Gone {
			return e.awaitGone(ctx, previous, check, request.Timeout, "wait_timeout")
		}
		return e.await(ctx, previous, check, request.Timeout, "wait_timeout", func(last Result) string {
			return check.missed(last, "", request.Timeout)
		})
	case "record-start", "record-stop":
		return e.record(ctx, request)
	case "install":
		return e.install(ctx, request.Path)
	case "set":
		return e.set(ctx, request.Setting, request.Value)
	case "stop":
		return e.stop(ctx, request.App)
	case "logs":
		logsCtx, cancel := context.WithTimeout(ctx, logsTimeout)
		defer cancel()
		result, err := e.call(logsCtx, Command{Op: "logs", Last: request.Last})
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: Result{Text: boundLog(result.Text)}}
	case "perf":
		perfCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		defer cancel()
		result, err := e.call(perfCtx, Command{Op: "perf"})
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: Result{Text: result.Text}}
	case "react":
		reactCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		defer cancel()
		result, err := e.call(reactCtx, Command{Op: "react", Filter: request.Filter, Port: request.Port})
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: result}
	case "shot":
		command.Op = "screenshot"
		shotCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		defer cancel()
		result, err := e.call(shotCtx, command)
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: result}
	case "swipe":
		if request.Ref == "" {
			break
		}
		element, ok := e.resolve(request.Ref)
		if !ok {
			return staleRef(request.Ref)
		}
		var refusal Response
		if command, refusal, ok = e.swipeOnRef(command, element); !ok {
			return refusal
		}
		gestureRef = element
	case "tap", "type", "hold":
		element, ok := e.resolve(request.Ref)
		if !ok {
			return staleRef(request.Ref)
		}
		if refusal, refused := e.expectVisible(request); refused {
			return refusal
		}
		if request.Op == "type" {
			if field, inside := fieldAround(e.published, element); inside {
				return failure("not_sent", "%s is a %s inside the text field %s, so nothing was sent. To type, use %s.", element.Ref, element.Role, field.Ref, field.Ref)
			}
		}
		if request.Op != "type" && showsDialog(e.screen) {
			found, refusal, ok := e.inDialog(ctx, []Element{element})
			if !ok {
				return refusal
			}
			element = found[0]
		}
		x, y, cover, clear := aim(e.screen.Elements, element, aimMargins[e.screen.FrameUnit])
		if !clear {
			return coveredFailure(e.screen, element, cover)
		}
		command.X, command.Y = x, y
		if request.Op == "type" {
			command.Op = "fill"
		}
	case "taps":
		if refusal, refused := e.expectVisible(request); refused {
			return refusal
		}
		var refusal Response
		var ok bool
		if command.Taps, tapped, refusal, ok = e.prepareTaps(ctx, request); !ok {
			return refusal
		}
		command.Gap = request.Gap
	}

	timeout := actionTimeout
	if request.Op == "open" || request.Op == "relaunch" {
		timeout = OpenTimeout
	}
	if request.measured() {
		timeout = measuredTapTimeout
	}
	timeout += TapsLength(command.Taps, command.Gap)
	previous := e.last()
	if request.Op == "open" || request.Op == "relaunch" {
		previous = printed{}
	}
	before := e.screen
	if isGesture(request.Op) {
		var current Result
		var refusal Response
		var ok bool
		if command, current, refusal, ok = e.clearOfKeyboard(ctx, command, gestureRef); !ok {
			return refusal
		}
		if len(before.Elements) > 0 {
			before = current
		}
	} else if request.Expect == "" && request.Op != "open" && request.Op != "relaunch" && len(before.Elements) > 0 {
		// The screen may have changed by itself since it was printed. Settling compares with what
		// is there now, or a slow action's unchanged screen would pass for its result.
		if current, err := e.readBefore(ctx); err == nil {
			if request.onRef() {
				if refusal, refused := dialogChanged(before, current); refused {
					return refusal
				}
			}
			before = current
		}
	}
	if _, link := Scheme(request.App); request.Op == "open" && link {
		// The app may have changed by itself since it was printed, and then its old screen would pass for
		// what the link led to. A screen that can't be read now, such as with no app open yet, is no reason
		// to stop. The trail doesn't get this one: it can be another app's.
		readCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		if current, err := e.call(readCtx, Command{Op: "snapshot", Quick: true}); err == nil {
			before = current
		}
		cancel()
	}
	actionCtx, cancel := context.WithTimeout(ctx, timeout)
	acted, err := e.act(actionCtx, command)
	cancel()
	switch {
	case err == nil:
	case errors.Is(err, ErrUnsupported) && request.measured():
		return failure("unsupported", "tap --frames and --trace work on Android only. Nothing was sent.")
	case errors.Is(err, ErrNotSent) && request.Op == "hide-keyboard" && strings.HasSuffix(err.Error(), noKeyboard):
		return Response{Result: Result{Text: "No keyboard is up, so nothing was sent."}}
	default:
		return e.actionFailure(request.Op, err)
	}
	e.forget()
	if request.Op == "open" || request.Op == "relaunch" {
		return e.firstScreen(ctx, before, acted.Launch, request.App)
	}
	if request.Expect != "" {
		sent := "The tap was sent"
		if request.Op == "taps" {
			sent = "The taps were sent"
			if stopped := acted.TapsSent.StoppedAfter; stopped > 0 {
				sent = fmt.Sprintf("The run stopped after %d of %s", stopped, plural(len(command.Taps), "tap", "taps"))
			}
		}
		response := e.await(ctx, previous, Check{Label: request.Expect}, expectTimeout, "expect_not_seen", func(Result) string {
			return fmt.Sprintf("%s, but %q did not appear.", sent, request.Expect)
		})
		if request.Op == "taps" {
			e.reportTaps(&response, acted.TapsSent, command.Taps, tapped, command.Gap)
			response.Note = joinNotes(acted.Note, response.Note)
		}
		response.Frames, response.Trace = acted.Frames, acted.Trace
		return response
	}
	wait := unchangedWait
	// A measured tap has already given the app time to react.
	if acted.Inert || request.measured() {
		wait = inertWait
	}
	scrolled := ""
	switch {
	case request.Op == "swipe" && request.Direction == "up":
		scrolled = "down"
	case request.Op == "swipe" && request.Direction == "down":
		scrolled = "up"
	case request.Op == "scroll" || request.Op == "swipe":
		scrolled = request.Direction
	}
	response := e.settle(ctx, previous, scrolled, before, settleQuiet, wait)
	response.Frames, response.Trace = acted.Frames, acted.Trace
	if request.Op == "taps" {
		e.reportTaps(&response, acted.TapsSent, command.Taps, tapped, command.Gap)
	}
	response.Note = joinNotes(acted.Note, response.Note)
	if scrolled != "" && response.Failure == nil && openedWindow(before, e.screen) {
		response.Note = strings.TrimPrefix(response.Note+"\n"+openedNote(request.Op, request.Direction), "\n")
	}
	return response
}

func joinNotes(first, second string) string {
	return strings.Trim(first+"\n"+second, "\n")
}

// expectVisible refuses a tap that expects a label which is already there.
func (e *Executor) expectVisible(request Request) (Response, bool) {
	if request.Expect == "" || !hasVisibleLabel(e.screen, request.Expect) {
		return Response{}, false
	}
	return failure("expect_already_visible", "%q is already on screen, so nothing was sent. Expect a label that appears after the tap.", request.Expect), true
}

// openedWindow reports whether a gesture left the same app on another window, such as a row it
// clicked opening a new screen. A gesture that moves to another app, like the launcher's feed, doesn't count.
func openedWindow(before, after Result) bool {
	return before.Window != "" && after.Window != "" && before.App == after.App && before.Window != after.Window
}

func openedNote(op, direction string) string {
	switch {
	case op == "swipe" && vertical(direction):
		return "This swipe opened a new screen or closed one. A view that doesn't scroll treats a swipe as a tap."
	case op == "swipe":
		return "This swipe opened a new screen. A list that doesn't scroll sideways treats a swipe as a tap."
	}
	return "This scroll opened a new screen. A view that doesn't scroll treats a scroll as a tap."
}

// actionFailure explains an action that a backend did not confirm.
func (e *Executor) actionFailure(op string, err error) Response {
	switch {
	case errors.Is(err, ErrUnsupported):
		return failure("unsupported", "%s is not supported yet on this platform. Nothing was sent.", op)
	case errors.Is(err, ErrBackendStopped):
		e.forget()
		return failure("backend_stopped", "%v", err)
	case errors.Is(err, ErrNotSent):
		return failure("not_sent", "%v", err)
	}
	e.forget()
	if errors.Is(err, ErrNotTyped) {
		return failure(NotTyped, "%v when it got the focus. The focus was sent. Run see, then type again.", err)
	}
	if errors.Is(err, ErrStoppedDuringAction) {
		return failure("outcome_unknown", "%s may or may not have reached the device: %v", op, err)
	}
	return failure("outcome_unknown", "%s may or may not have reached the device: %v\nRun see before trying again.", op, err)
}

// stop closes an app. The screen it leaves is not read: on iOS there is no app left to read.
func (e *Executor) stop(ctx context.Context, app string) Response {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	result, err := e.act(ctx, Command{Op: "stop", App: app})
	if err != nil {
		return e.actionFailure("stop", err)
	}
	e.forget()
	return Response{Result: Result{Text: result.Text}}
}

func staleRef(ref string) Response {
	return failure("stale_ref", "%s is not on the last printed screen, so nothing was sent. Run see for current refs.", ref)
}

func (e *Executor) readBefore(ctx context.Context) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	screen, err := e.call(ctx, Command{Op: "snapshot", Quick: true})
	if err == nil {
		e.observeBefore(screen)
	}
	return screen, err
}

func showsDialog(screen Result) bool {
	return slices.ContainsFunc(screen.Elements, func(element Element) bool { return element.Role == systemDialogRole })
}

// holdStill returns the screen as it is once it has stopped moving, if it shows a system dialog, and
// as it was given otherwise.
func (e *Executor) holdStill(ctx context.Context, screen Result) Result {
	if !showsDialog(screen) {
		return screen
	}
	ctx, cancel := context.WithTimeout(ctx, dialogCap)
	defer cancel()
	since := time.Now()
	for ctx.Err() == nil {
		e.pause(ctx, max(dialogQuiet-time.Since(since), time.Millisecond))
		next, err := e.call(ctx, Command{Op: "snapshot"})
		switch {
		case errors.Is(err, ErrBackendStopped):
			return screen
		case err != nil:
		case !sameElements(next.Elements, screen.Elements):
			screen, since = next, time.Now()
		case time.Since(since) >= dialogQuiet:
			return next
		}
	}
	return screen
}

// inDialog finds where printed elements of a system dialog are once the dialog holds still, because
// a touch at an old place can land on another of the dialog's buttons. It refuses unless the same
// dialog is up with exactly one element of the role, label and id of each.
func (e *Executor) inDialog(ctx context.Context, wanted []Element) ([]Element, Response, bool) {
	screen, err := e.readBefore(ctx)
	if err != nil {
		return nil, failure("not_sent", "the system dialog could not be read again, so nothing was sent. Run see."), false
	}
	screen = e.holdStill(ctx, screen)
	e.observeBefore(screen)
	elements := compact(screen.Elements)
	var found []Element
	for _, element := range wanted {
		var same []Element
		for _, now := range elements {
			if now.Role == element.Role && now.Label == element.Label && now.ID == element.ID {
				same = append(same, now)
			}
		}
		if len(same) == 1 {
			same[0].Ref = element.Ref
			found = append(found, same[0])
		}
	}
	if len(found) == len(wanted) && dialogLabel(elements) == dialogLabel(e.published) {
		e.screen = screen
		return found, Response{}, true
	}
	message := "the system dialog changed after it was printed, so nothing was sent. This is it now."
	if !showsDialog(screen) {
		message = "the system dialog is gone, so nothing was sent. This is the screen now."
	}
	response := failure("not_sent", "%s", message)
	response.Result = full(e.publish(screen, e.last(), ""))
	return nil, response, false
}

// dialogChanged refuses an action on a ref when a system dialog appeared or went away between the
// printed screen and now, because the ref's point now belongs to something else.
func dialogChanged(printed, current Result) (Response, bool) {
	switch was, now := showsDialog(printed), showsDialog(current); {
	case now && !was:
		return failure("not_sent", "a system dialog appeared over the app, so nothing was sent. Run see, then tap one of its buttons."), true
	case was && !now:
		return failure("not_sent", "the system dialog is gone, so nothing was sent. Run see for the screen."), true
	}
	return Response{}, false
}

func readFailure(err error) Response {
	switch {
	case errors.Is(err, ErrBackendStopped):
		return failure("backend_stopped", "%v", err)
	default:
		return failure("read_failed", "%v", err)
	}
}

// pause waits until another read of the screen is worth making.
func (e *Executor) pause(ctx context.Context, limit time.Duration) {
	if watcher, ok := e.Backend.(Watcher); ok {
		watcher.WaitChange(ctx, max(min(limit, changeWait), time.Millisecond))
		return
	}
	timer := time.NewTimer(min(limit, pollInterval))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// await reads the screen until what the check describes is in a fresh read. A Watcher's quick reads
// can catch an animation halfway, so with one it also waits for the found elements to hold still.
// missed makes the message of a timeout from the last screen. awaitGone is for a check with Gone.
func (e *Executor) await(ctx context.Context, previous printed, check Check, timeout time.Duration, code string, missed func(Result) string) Response {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last, match Result
	var matched []Element
	var readErr error
	var firstMatch, sameSince time.Time
	read := false
	_, quick := e.Backend.(Watcher)
	for ctx.Err() == nil {
		screen, err := e.call(ctx, Command{Op: "snapshot", Quick: quick, Idle: true})
		if err == nil {
			last, read = screen, true
			found, private := check.find(screen)
			switch {
			case len(found) == 0 && private:
				response := failure("password_field", "%q is or may be a password field, so its value can't be compared.", check.Label)
				response.Result = full(e.publish(screen, previous, ""))
				return response
			case len(found) == 0:
				match = Result{}
			case !quick:
				return Response{Result: e.publish(e.holdStill(ctx, screen), previous, "")}
			case match.Elements != nil && sameElements(found, matched):
				if time.Since(sameSince) >= expectQuiet {
					return Response{Result: e.publish(e.holdStill(ctx, screen), previous, "")}
				}
			default:
				match, matched, sameSince = screen, found, time.Now()
				if firstMatch.IsZero() {
					firstMatch = sameSince
				}
			}
			if match.Elements != nil && time.Since(firstMatch) >= expectCap {
				return Response{Result: e.publish(e.holdStill(ctx, screen), previous, "")}
			}
		} else if ctx.Err() == nil {
			readErr = err
			if errors.Is(err, ErrBackendStopped) {
				break
			}
		}
		limit := changeWait
		if match.Elements != nil {
			limit = expectQuiet - time.Since(sameSince)
		}
		e.pause(ctx, limit)
	}
	if match.Elements != nil {
		return Response{Result: e.publish(match, previous, "")}
	}
	return e.unmet(previous, last, read, readErr, code, missed(last))
}

// appIsUp reports whether a screen read after open or relaunch is the app's own UI: not another
// app's, and with something to touch. A splash or loading screen has nothing to touch.
func appIsUp(screen Result) bool {
	if showsDialog(screen) {
		return true
	}
	return !screen.Foreign && slices.ContainsFunc(screen.Elements, func(element Element) bool {
		return element.Blocks && element.hasVisibleRect()
	})
}

// expoLauncherTexts are both on the home page of Expo's development launcher, on iOS and Android.
var expoLauncherTexts = []string{"Development Build", "DEVELOPMENT SERVERS"}

// showsExpoLauncher reports whether a screen is the page where a development build made with Expo
// lets you pick a server. A build that starts by itself shows it for a moment, with controls that work.
func showsExpoLauncher(screen Result) bool {
	return !slices.ContainsFunc(expoLauncherTexts, func(text string) bool {
		return !slices.ContainsFunc(screen.Elements, func(element Element) bool {
			return element.Role == "text" && element.Label == text
		})
	})
}

// isBlank reports whether a screen has nothing to read or touch, as while an app reloads, or for good
// in an app that draws everything itself.
func isBlank(screen Result) bool { return len(compact(withoutKeys(screen.Elements))) == 0 }

// blankWait is how long a running app may show a blank screen after an open of target, and reloads
// whether the open can have made it reload.
func (e *Executor) blankWait(target string) (wait time.Duration, reloads bool) {
	if _, link := Scheme(target); link {
		return cmp.Or(e.loadLimit, loadTimeout), true
	}
	return blankAppWait, false
}

// wasBlank reports whether the screen from before an open is known to have been as blank as this one,
// so that the open changed nothing.
func wasBlank(before, screen Result) bool {
	read := len(before.Elements) > 0 || before.FrameUnit != ""
	return read && !before.Foreign && isBlank(before) && before.App == screen.App
}

const (
	loadingNote  = "The app may still be loading. This is what's on screen now. Use wait for a label of the app, or see."
	launcherNote = "This is Expo's development launcher. The app may still be loading, or its server may be down. Use wait for a label of the app, or see."
	// sameNote is for a link into a running app. An app can take seconds to start on a reload.
	sameNote = "The screen is the same as before the link. If the link reloads the app, wait for a label of the new screen, or use relaunch with the link."
	// notInFront is what a backend says when it can't read the opened app because it isn't in front.
	notInFront = "the app opened in this session is not in the foreground"
)

// startNote says what is wrong with the last screen read after open or relaunch, if it isn't the app's own UI.
func startNote(screen Result, started bool) string {
	switch {
	case started && showsExpoLauncher(screen):
		return launcherNote
	case screen.Foreign && !showsDialog(screen) && screen.App != "":
		return "The app that was opened is not in front, " + screen.App + " is. " + loadingNote
	case !appIsUp(screen):
		return loadingNote
	}
	return ""
}

// firstScreen reads the screen after open or relaunch until the app's own UI has held still. launch
// is how long it must hold still if the app was just started, because a starting app can show a
// screen of controls that it then replaces. It is zero for an app that was already running. In an app
// that was just started, Expo's launcher counts as loading until it has been there for launcherWait.
// An app that was already running and goes blank for bareQuiet after a link has reloaded, so from then
// on it counts as just started. target is what was opened.
func (e *Executor) firstScreen(ctx context.Context, before Result, launch time.Duration, target string) Response {
	blank, reloads := e.blankWait(target)
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(e.loadLimit, loadTimeout))
	defer cancel()
	launcherLimit := cmp.Or(e.launcherLimit, launcherWait)
	start := time.Now()
	var last Result
	var sameSince, launcherSince, blankSince time.Time
	var readErr error
	read, shown, reacted := false, false, false
	for ctx.Err() == nil {
		readStart := time.Now()
		screen, err := e.call(ctx, Command{Op: "snapshot", Idle: true})
		empty := err == nil && !screen.Foreign && isBlank(screen)
		switch {
		case err != nil:
		case !empty:
			blankSince, shown = time.Time{}, shown || !screen.Foreign
		case blankSince.IsZero():
			blankSince = readStart
		}
		loading := empty && (shown || !wasBlank(before, screen))
		if loading && reloads && readStart.Sub(blankSince) >= bareQuiet {
			launch = max(launch, LaunchQuiet)
		}
		reacted = reacted || err == nil && !sameElements(screen.Elements, before.Elements)
		need := max(launch, settleQuiet)
		launcher := err == nil && launch > 0 && showsExpoLauncher(screen)
		if launcher && launcherSince.IsZero() {
			launcherSince = readStart
		}
		switch {
		case err == nil:
			if !read || screen.Foreign != last.Foreign || !sameElements(screen.Elements, last.Elements) {
				last, read, sameSince = screen, true, time.Now()
				break
			}
			held := readStart.Sub(sameSince)
			up := appIsUp(screen) && (!launcher || time.Since(launcherSince) >= launcherLimit)
			if !up {
				need = bareQuiet
			}
			changed := !sameElements(screen.Elements, before.Elements)
			bare := launch == 0 && !screen.Foreign
			if loading {
				bare = bare && readStart.Sub(blankSince) >= blank
			}
			if (up || bare) && held >= need && (changed || time.Since(start) >= unchangedWait) {
				result := e.publish(e.holdStill(ctx, screen), printed{}, "")
				switch {
				case launcher:
					result.Note = launcherNote
				case !up && (empty || changed):
					result.Note = loadingNote
				case reloads && launch == 0 && !reacted:
					result.Note = sameNote
				}
				return Response{Result: result}
			}
		case ctx.Err() == nil:
			readErr = err
		}
		if errors.Is(err, ErrBackendStopped) {
			break
		}
		limit := changeWait
		if read && time.Since(sameSince) < need {
			limit = need - time.Since(sameSince)
		}
		e.pause(ctx, limit)
	}
	if read {
		result := e.publish(e.holdStill(context.WithoutCancel(ctx), last), printed{}, "")
		result.Note = cmp.Or(startNote(last, launch > 0), result.Note)
		return Response{Result: result}
	}
	if readErr != nil && strings.HasSuffix(readErr.Error(), notInFront) {
		return failure("screen_unread", "The action was sent, but the app is not in front, so its screen could not be read. Another app may have opened, or the app may have closed.\nUse shot to look, or open to go to an app.")
	}
	if readErr == nil {
		readErr = errNoAnswer
	}
	return failure("screen_unread", "The action was sent, but the new screen could not be read: %v\nRun see.", readErr)
}

// settle reads the screen until it has read the same for quiet. A screen that still matches
// the one from before the action counts only after unchanged, because the action may not have shown yet.
func (e *Executor) settle(ctx context.Context, previous printed, scrolled string, before Result, quiet, unchanged time.Duration) Response {
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	start := time.Now()
	var last Result
	var sameSince time.Time
	var readErr error
	read := false
	for ctx.Err() == nil {
		readStart := time.Now()
		screen, err := e.call(ctx, Command{Op: "snapshot", Idle: true})
		switch {
		case err == nil:
			if !read || !sameElements(screen.Elements, last.Elements) {
				last, read, sameSince = screen, true, time.Now()
				break
			}
			changed := !sameElements(screen.Elements, before.Elements)
			if readStart.Sub(sameSince) >= quiet && (changed || time.Since(start) >= unchanged) {
				return Response{Result: e.publish(e.holdStill(ctx, screen), previous, scrolled)}
			}
		case ctx.Err() == nil:
			readErr = err
		}
		if errors.Is(err, ErrBackendStopped) {
			break
		}
		limit := changeWait
		if read && time.Since(sameSince) < quiet {
			limit = quiet - time.Since(sameSince)
		}
		e.pause(ctx, limit)
	}
	if read {
		return Response{Result: e.publish(e.holdStill(context.WithoutCancel(ctx), last), previous, scrolled)}
	}
	if readErr == nil {
		readErr = errNoAnswer
	}
	return failure("screen_unread", "The action was sent, but the new screen could not be read: %v\nRun see.", readErr)
}
