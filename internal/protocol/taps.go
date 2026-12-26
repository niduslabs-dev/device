package protocol

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultGap, MinGap and MaxGap are the time from the start of one tap of a run to the start of the
	// next. A tap can stay down for nearly all of its gap, so a longer gap could make it a long press.
	DefaultGap = 100 * time.Millisecond
	MinGap     = 30 * time.Millisecond
	MaxGap     = 300 * time.Millisecond
	// MaxTaps and MaxTapsLength limit one run, because it can't be stopped once it is sent.
	MaxTaps       = 50
	MaxTapsLength = 10 * time.Second
	// MinHold is the shortest press that can be asked for by its length.
	MinHold = 100 * time.Millisecond
	// unevenGap is how much longer than the usual gap one must be to be printed: a frame at 60 Hz.
	unevenGap = 17 * time.Millisecond
	// touchFrames is how many frames a second the iOS simulator has. A touch lands on one of them.
	touchFrames = 60
)

// FrameGap is a gap rounded up to whole frames of the iOS simulator. iOS sends taps with this gap, so
// that they are never closer than asked.
func FrameGap(gap time.Duration) time.Duration {
	frames := (gap*touchFrames + time.Second - 1) / time.Second
	return frames * time.Second / touchFrames
}

// TapPoint is one tap of a run. Hold is how long it stays down, or 0 for an ordinary tap.
type TapPoint struct {
	X, Y int
	Hold time.Duration
	// Key is set for a key that came from a KeyReader.
	Key bool
	// Press is the character, or deleteKey, to send as a key press to the focused field in place of a
	// touch. The point is then 0,0.
	Press string
}

// TapsSent is what a backend says about a run of taps that it sent.
type TapsSent struct {
	// Downs returns when each tap went down, on any one clock. It is nil, or returns nothing, when the
	// backend can't measure that. It may finish work that was started with the taps, so the core
	// calls it once, after it has read the screen.
	Downs func() []time.Duration
	// StoppedAfter is the last tap that was sent, counted from 1, when the backend stopped early. It
	// is 0 when all were sent. A run that stopped before its first tap is ErrNotSent.
	StoppedAfter int
	// Unwatched is set by a backend that sends every tap whatever happens to the screen meanwhile.
	Unwatched bool
}

// TapRun is the report of a run of taps.
type TapRun struct {
	Taps         int   `json:"taps"`
	StoppedAfter int   `json:"stopped_after,omitempty"`
	GapMS        int64 `json:"gap_ms"`
	// MeasuredMS is the middle one of the gaps between two taps, and LongestMS the longest. They leave out
	// the gap after a held tap, and are missing when they were not measured.
	MeasuredMS float64 `json:"measured_gap_ms,omitempty"`
	LongestMS  float64 `json:"longest_gap_ms,omitempty"`
	// Unmeasured is set when there were gaps, but how long they were is not known.
	Unmeasured bool `json:"unmeasured,omitempty"`
	// KeyPresses is set when the keyboard's keys were sent as key presses, because it didn't show them.
	KeyPresses bool `json:"sent_as_key_presses,omitempty"`
}

// Line is the report as it is printed above the screen.
func (r TapRun) Line() string {
	line := plural(r.Taps, "tap", "taps")
	if r.StoppedAfter > 0 {
		line = fmt.Sprintf("stopped after %d of %s", r.StoppedAfter, line)
	}
	switch {
	case r.Unmeasured:
		line += fmt.Sprintf(", gap %d ms asked, not measured", r.GapMS)
	case r.MeasuredMS > 0:
		line += fmt.Sprintf(", gap %d ms asked, %.0f ms measured", r.GapMS, r.MeasuredMS)
		if r.LongestMS-r.MeasuredMS > milliseconds(unevenGap) {
			line += fmt.Sprintf(", the longest %.0f ms", r.LongestMS)
		}
	}
	if r.KeyPresses {
		line += "\nThe keyboard hides its keys, so they were sent as key presses, not touches."
	}
	return line + "\n"
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// tapTarget is one word given to taps: a ref or a label, and what its suffix asks for.
type tapTarget struct {
	name  string
	times int
	hold  time.Duration
	// repeats and holds say which suffix the word had.
	repeats, holds bool
}

var (
	repeatSuffix = regexp.MustCompile(`^x([1-9][0-9]*)$`)
	holdSuffix   = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(ms|s)$`)
	// nearSuffix is what somebody could write who meant a suffix.
	nearSuffix = regexp.MustCompile(`(?i)^\s*([x*×]\s*[0-9]*|[0-9]+\s*[x*×]|[0-9]+([.,][0-9]+)?\s*(ms|msec|s|secs?|seconds?|m|min)?)\s*$`)
)

// parseTapTarget splits a word into its name and suffix. Without a valid suffix the whole word is the name.
func parseTapTarget(word string) tapTarget {
	whole := tapTarget{name: word, times: 1}
	colon := strings.LastIndexByte(word, ':')
	if colon < 1 {
		return whole
	}
	name, suffix := word[:colon], word[colon+1:]
	if match := repeatSuffix.FindStringSubmatch(suffix); match != nil {
		times, err := strconv.Atoi(match[1])
		if err != nil || times > MaxTaps {
			// Any number over the limit is refused the same way.
			times = MaxTaps + 1
		}
		return tapTarget{name: name, times: times, repeats: true}
	}
	if holdSuffix.MatchString(suffix) {
		if hold, err := time.ParseDuration(suffix); err == nil {
			return tapTarget{name: name, times: 1, hold: hold, holds: true}
		}
	}
	return whole
}

// TapSuffix returns the valid suffix of a word given to taps with its colon, or "".
func TapSuffix(word string) string { return word[len(parseTapTarget(word).name):] }

func validateTaps(targets []string, gap time.Duration) error {
	if len(targets) == 0 {
		return errors.New("taps needs at least one ref or label")
	}
	if gap < MinGap || gap > MaxGap {
		return fmt.Errorf("--gap takes a duration from %s to %s, such as %s", MinGap, MaxGap, DefaultGap)
	}
	count := 0
	var run []TapPoint
	for _, word := range targets {
		if strings.TrimSpace(word) == "" {
			return errors.New("a target of taps is empty")
		}
		target := parseTapTarget(word)
		if target.holds && (target.hold < MinHold || target.hold > MaxTapsLength) {
			return fmt.Errorf("a hold takes a duration from %s to %s, such as Delete:800ms", MinHold, MaxTapsLength)
		}
		count += target.times
		run = append(run, slices.Repeat([]TapPoint{{Hold: target.hold}}, target.times)...)
	}
	if count > MaxTaps {
		return fmt.Errorf("taps sends at most %d taps in one call. Use more calls", MaxTaps)
	}
	if length := TapsLength(run, gap); length > MaxTapsLength {
		return fmt.Errorf("these taps would take %s and one call takes at most %s. Use a shorter --gap or more calls", length.Round(time.Millisecond), MaxTapsLength)
	}
	return nil
}

// TapsLength is how long a run lasts: a gap for each tap, and for a held one also its hold. Nothing
// follows a hold that ends the run. It counts what iOS needs, which rounds the gap up and skips the one
// after a hold, on both platforms, so that they take the same runs.
func TapsLength(taps []TapPoint, gap time.Duration) time.Duration {
	gap = FrameGap(gap)
	var length time.Duration
	for _, tap := range taps {
		length += tap.Hold + gap
	}
	if len(taps) > 0 && taps[len(taps)-1].Hold > 0 {
		length -= gap
	}
	return length
}

// untappable are the roles that a label doesn't find, because they show something and take no touch.
var untappable = []string{"text", "image", keyboardRole, systemDialogRole}

// tapFinder finds the targets of one run of taps. It reads the keyboard's keys at most once, and only
// for a label while the keyboard is up.
type tapFinder struct {
	*Executor
	ctx      context.Context
	read     bool
	keyboard Keyboard
	keysErr  error
}

const (
	// pressRole is the role of a keyboard key that is not shown, and deleteKey the label of the one that
	// has a name in place of a character.
	pressRole = "key-press"
	deleteKey = "Delete"
	// A keyboard that is at least this part of the screen wide and high shows something else than keys
	// for characters, such as emoji. A smaller one is only a toolbar.
	panelWidth, panelHeight = 0.5, 0.15
)

// key finds the keyboard's key with the label, for a backend that doesn't print the keys. up reports
// whether there is such a keyboard.
func (e *tapFinder) key(label string) (found []Element, up bool) {
	reader, separate := e.Backend.(KeyReader)
	if _, up := gestureLimit(e.screen); !separate || !up || showsDialog(e.screen) {
		return nil, false
	}
	if !e.read {
		ctx, cancel := context.WithTimeout(e.ctx, actionTimeout)
		defer cancel()
		e.read = true
		e.keyboard, e.keysErr = reader.Keys(ctx)
	}
	for _, key := range e.keyboard.Keys {
		if strings.Join(strings.Fields(key.Label), " ") == label {
			found = append(found, key)
		}
	}
	return found, true
}

// keysHidden reports whether the keyboard is up as a toolbar that has no key for any character, as when
// the device has a hardware keyboard or a stylus.
func (e *tapFinder) keysHidden() bool {
	if e.keysErr != nil || slices.ContainsFunc(e.keyboard.Keys, func(key Element) bool { return utf8.RuneCountInString(key.Label) == 1 }) {
		return false
	}
	width, height := float64(screenWidth(e.screen))*panelWidth, float64(screenHeight(e.screen))*panelHeight
	return !slices.ContainsFunc(e.screen.Elements, func(part Element) bool {
		return part.Role == keyboardRole && float64(part.Width) >= width && float64(part.Height) >= height
	})
}

// press is the key to press for a label while the keyboard hides its keys.
func (e *tapFinder) press(label string) (Element, bool) {
	if utf8.RuneCountInString(label) != 1 && label != deleteKey {
		return Element{}, false
	}
	return Element{Role: pressRole, Label: label}, true
}

// hiddenKey reports whether the first page of the keyboard would show a key with the label. A keyboard
// has digits in every field, and letters in one that takes them.
func (e *tapFinder) hiddenKey(label string) bool {
	if !e.read || !e.keysHidden() || !e.keyboard.Editable || len(label) != 1 {
		return false
	}
	char := label[0] | 0x20
	return label[0] >= '0' && label[0] <= '9' || e.keyboard.Letters && char >= 'a' && char <= 'z'
}

// pressKeys turns every keyboard key of a run into a key press if one of them has to be, so that a run
// never has both. It refuses what a key press can't do.
func (e *tapFinder) pressKeys(targets []tapTarget, elements []Element) (Response, bool) {
	if !slices.ContainsFunc(elements, func(element Element) bool { return element.Role == pressRole }) {
		return Response{}, true
	}
	if !e.keyboard.Editable {
		return failure("not_sent", "the keyboard hides its keys and no text field has the focus, so nothing was sent. Tap the field first."), false
	}
	for index, element := range elements {
		if element.Ref != "" {
			continue
		}
		pressed, ok := e.press(element.Label)
		if !ok {
			return failure("not_sent", "the keyboard hides its keys, and %q can't be sent as a key press, so nothing was sent.", targets[index].name), false
		}
		if targets[index].holds {
			return failure("not_sent", "the keyboard hides its keys, and a key press can't be held, so nothing was sent. Write %s:x5 to repeat it.", targets[index].name), false
		}
		elements[index] = pressed
	}
	return Response{}, true
}

// noKey is the refusal for a label that is neither on the screen nor on the keyboard that is up.
func (e *tapFinder) noKey(name string) Response {
	switch {
	case errors.Is(e.keysErr, ErrNoKeyboard):
		return failure("stale_ref", "%q is not on the last printed screen, and the keyboard that was up has closed, so nothing was sent. Run see for the screen.", name)
	case e.keysErr != nil:
		return failure("not_sent", "%q is not on the last printed screen, and the keyboard's keys could not be read, so nothing was sent: %v", name, e.keysErr)
	case e.keysHidden():
		return failure("stale_ref", "%q is not on the last printed screen, so nothing was sent. The keyboard hides its keys, and then only single characters and Delete can be sent.", name)
	}
	return failure("stale_ref", "%q is not on the last printed screen and not a key of the keyboard as it is now, so nothing was sent. Letters are named as the keys show them, such as A while shift is on.", name)
}

// find finds the element with the ref or, if there is none, the control or keyboard key with the exact
// label. An element without a ref is a key.
func (e *tapFinder) find(name string) (element Element, refusal Response, ok bool) {
	if element, ok := e.resolve(name); ok && !e.inFlow {
		return element, Response{}, true
	}
	label := strings.Join(strings.Fields(name), " ")
	keys, keyboard := e.key(label)
	var controls []Element
	shown := false
	for _, element := range e.published {
		if element.Label == "" || element.Label != label {
			continue
		}
		shown = true
		if element.Blocks || !slices.Contains(untappable, element.Role) {
			controls = append(controls, element)
		}
	}
	switch {
	case len(keys) > 0 && len(controls) > 0:
		return Element{}, failure("not_sent", "%q is a key of the keyboard and also the label of a control (%s), so nothing was sent. To tap the control, use its ref.", name, controls[0].Ref), false
	case len(controls) > 0 && e.hiddenKey(label):
		return Element{}, failure("not_sent", "%q is a key of the keyboard, which hides its keys now, and also the label of a control (%s), so nothing was sent. To tap the control, use its ref.", name, controls[0].Ref), false
	case len(keys) == 1:
		return keys[0], Response{}, true
	case len(keys) > 1:
		return Element{}, failure("not_sent", "%q is the label of %d keys of the keyboard, so nothing was sent.", name, len(keys)), false
	case len(controls) == 1:
		return controls[0], Response{}, true
	case len(controls) > 1:
		var refs []string
		for _, control := range controls {
			refs = append(refs, control.Ref)
		}
		return Element{}, failure("not_sent", "%q is the label of %d controls (%s), so nothing was sent. Use the ref of the one you want.", name, len(controls), strings.Join(refs, ", ")), false
	case keyboard && e.keysHidden():
		if pressed, ok := e.press(label); ok {
			return pressed, Response{}, true
		}
		if !shown {
			return Element{}, e.noKey(name), false
		}
		fallthrough
	case shown:
		return Element{}, failure("not_sent", "%q is on the last printed screen, but not as a control, so nothing was sent. To tap it anyway, use its ref.", name), false
	case keyboard:
		return Element{}, e.noKey(name), false
	}
	return Element{}, failure("stale_ref", "%q is not on the last printed screen, so nothing was sent. Run see for the current refs and labels.", name), false
}

// target finds what a word given to taps stands for. A word that isn't on the screen but is
// one with a mistyped suffix gets an answer that shows the right form.
func (e *tapFinder) target(word string) (tapTarget, Element, Response, bool) {
	target := parseTapTarget(word)
	element, refusal, ok := e.find(target.name)
	if ok {
		return target, element, Response{}, true
	}
	if colon := strings.LastIndexByte(target.name, ':'); colon > 0 && refusal.Failure.Code == "stale_ref" {
		name, suffix := target.name[:colon], target.name[colon+1:]
		if element, _, found := e.find(name); found && nearSuffix.MatchString(suffix) {
			if target.repeats || target.holds {
				return target, element, failure("not_sent", "%q has two suffixes and a target takes one, so nothing was sent. Write %s:x5 to repeat a tap, or %s:800ms to hold it.", word, name, name), false
			}
			return target, element, failure("not_sent", "%q has a suffix that taps doesn't know, so nothing was sent. Write %s:x5 to repeat a tap, or %s:800ms to hold it.", word, name, name), false
		}
	}
	return target, Element{}, refusal, false
}

// prepareTaps finds and hit-tests every target of a run. With ok false nothing may be sent. tapped has
// the element of each tap.
func (e *Executor) prepareTaps(ctx context.Context, request Request) (taps []TapPoint, tapped []Element, refusal Response, ok bool) {
	targets := make([]tapTarget, len(request.Targets))
	elements := make([]Element, len(request.Targets))
	finder := &tapFinder{Executor: e, ctx: ctx}
	for index, word := range request.Targets {
		if targets[index], elements[index], refusal, ok = finder.target(word); !ok {
			return nil, nil, refusal, false
		}
	}
	if refusal, ok = finder.pressKeys(targets, elements); !ok {
		return nil, nil, refusal, false
	}
	observed := make([]ObservedTap, len(elements))
	for index, element := range elements {
		observed[index].Ref, observed[index].Key = element.Ref, element.Ref == ""
	}
	e.observed.Taps = observed
	if showsDialog(e.screen) {
		if elements, refusal, ok = e.inDialog(ctx, elements); !ok {
			return nil, nil, refusal, false
		}
	}
	for index, element := range elements {
		if element.Role == pressRole {
			for range targets[index].times {
				taps = append(taps, TapPoint{Press: element.Label})
				tapped = append(tapped, element)
			}
			continue
		}
		if element.Ref == "" {
			// The backend read the key just now, and checks that nothing is over it.
			observed[index].X, observed[index].Y = element.X+element.Width/2, element.Y+element.Height/2
			for range targets[index].times {
				taps = append(taps, TapPoint{X: observed[index].X, Y: observed[index].Y, Hold: targets[index].hold, Key: true})
				tapped = append(tapped, element)
			}
			continue
		}
		x, y, cover, clear := aim(e.screen.Elements, element, aimMargins[e.screen.FrameUnit])
		if !clear {
			if targets[index].name != element.Ref {
				element.Ref = fmt.Sprintf("%q (%s)", targets[index].name, element.Ref)
			}
			return nil, nil, coveredFailure(e.screen.Elements, element, cover), false
		}
		observed[index].X, observed[index].Y = x, y
		for range targets[index].times {
			taps = append(taps, TapPoint{X: x, Y: y, Hold: targets[index].hold})
			tapped = append(tapped, element)
		}
	}
	return taps, tapped, Response{}, true
}

// reportTaps adds to the response what is known about a run of taps that was sent. Call it once the
// screen has been read.
func (e *Executor) reportTaps(response *Response, sent TapsSent, taps []TapPoint, tapped []Element, gap time.Duration) {
	run := &TapRun{Taps: len(taps), StoppedAfter: sent.StoppedAfter, GapMS: gap.Milliseconds(),
		KeyPresses: slices.ContainsFunc(taps, func(tap TapPoint) bool { return tap.Press != "" })}
	if sent.StoppedAfter > 0 {
		taps, tapped = taps[:sent.StoppedAfter], tapped[:sent.StoppedAfter]
	}
	var downs []time.Duration
	if sent.Downs != nil {
		downs = sent.Downs()
	}
	var gaps []time.Duration
	for index := 1; index < len(taps); index++ {
		if taps[index-1].Hold > 0 {
			continue
		}
		if len(downs) != len(taps) || downs[index] <= downs[index-1] {
			run.Unmeasured, gaps = true, nil
			break
		}
		gaps = append(gaps, downs[index]-downs[index-1])
	}
	if len(gaps) > 0 {
		slices.Sort(gaps)
		run.MeasuredMS, run.LongestMS = milliseconds(gaps[len(gaps)/2]), milliseconds(gaps[len(gaps)-1])
	}
	response.Taps = run
	// Without a screen read after the taps, nothing is known to be gone.
	if sent.Unwatched && e.observed.After != nil && e.keysGone(tapped) {
		response.Note = strings.TrimSuffix("Controls you tapped are gone from the screen. Taps sent after they went may have landed on what replaced them.\n"+response.Note, "\n")
	}
}

// keysGone reports whether an element tapped before the last tap is not on the printed screen any more.
func (e *Executor) keysGone(tapped []Element) bool {
	for _, element := range tapped[:max(len(tapped)-1, 0)] {
		if !slices.ContainsFunc(e.published, func(now Element) bool {
			// A keyboard's letter keys change case as they are tapped.
			return now.Ref == element.Ref || now.Role == element.Role && strings.EqualFold(now.Label, element.Label) && now.ID == element.ID
		}) {
			return true
		}
	}
	return false
}
