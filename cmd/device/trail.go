package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/session"
	"niduslabs.dev/device/internal/trail"
)

const (
	trailUsage = "usage: device trail, device trail <n>, device trail <n> <step>, or device trail on|off [android:<serial>]"
	trailOn    = trail.Name + " on"
	trailOff   = trail.Name + " off"

	// listedSessions, listedLines and listedLabels are how much of a longer list is printed.
	listedSessions = 20
	listedLines    = 12
	listedLabels   = 5

	startedForm = "2 Jan 3:04 pm"
	stepForm    = "2 Jan 3:04:05 pm"

	resultIndent = "      "
	screenIndent = "  "

	leftOutMark = "  (text left out)"
)

func parseTrail(parsed command, words []string) (command, error) {
	parsed.verb = trail.Name
	if len(words) == 0 {
		return parsed, nil
	}
	if len(words) > 2 {
		return parsed, usageError(trailUsage)
	}
	if words[0] == "on" || words[0] == "off" {
		parsed.verb += " " + words[0]
		if len(words) == 2 {
			// An empty name would stand for every device.
			if parsed.target = strings.TrimSpace(words[1]); parsed.target == "" {
				return parsed, usageError(trailUsage)
			}
		}
		return parsed, nil
	}
	numbers := []*int{&parsed.saved, &parsed.step}
	for index, word := range words {
		number, err := strconv.Atoi(word)
		if err != nil || number < 1 {
			return parsed, usageError(trailUsage)
		}
		*numbers[index] = number
	}
	return parsed, nil
}

func switchTrail(parsed command, stdout io.Writer) error {
	on := parsed.verb == trailOn
	phone, err := session.SwitchTrail(parsed.target, on)
	if err != nil {
		return err
	}
	dir, err := session.TrailDir()
	if err != nil {
		return err
	}
	off := trail.Off(dir)
	if parsed.json {
		return writeJSON(stdout, struct {
			On     bool   `json:"on"`
			Device string `json:"device,omitempty"`
			// AllOff is set when a phone was turned on while the trail is off for every device.
			AllOff bool   `json:"all_off,omitempty"`
			Folder string `json:"folder"`
		}{on, phone, on && off, dir})
	}
	switch {
	case on && phone == "":
		fmt.Fprintf(stdout, "The trail is on. New sessions are saved in %s\n", dir)
		fmt.Fprintln(stdout, "A phone's sessions are saved only if that phone is turned on too: device trail on android:<serial>")
		return nil
	case on && off:
		fmt.Fprintf(stdout, "%s is turned on, but the trail is still off for every device, so nothing is saved. To turn it on: device trail on\n", phone)
		return nil
	case on:
		fmt.Fprintf(stdout, "The trail is on for %s. Its new sessions are saved in %s\n", phone, dir)
		return nil
	case phone == "":
		fmt.Fprintln(stdout, "The trail is off. Nothing more is saved, on any device.")
	default:
		fmt.Fprintf(stdout, "The trail is off for %s. Nothing more is saved from it.\n", phone)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl")); len(files) > 0 {
		fmt.Fprintf(stdout, "Sessions saved earlier stay until they are %d days old, in %s\n", int(trail.Life.Hours()/24), dir)
	}
	return nil
}

func showTrail(parsed command, stdout io.Writer) error {
	dir, err := session.TrailDir()
	if err != nil {
		return err
	}
	if parsed.saved == 0 {
		return listTrail(dir, parsed.json, stdout)
	}
	record, err := trail.Open(dir, parsed.saved)
	if errors.Is(err, trail.ErrNone) {
		return &session.Error{Code: "no_such_session", Message: fmt.Sprintf("There is no saved session %d. To list them: device trail", parsed.saved)}
	}
	if err != nil {
		return err
	}
	if parsed.step > 0 {
		return showStep(record, parsed.step, parsed.json, stdout)
	}
	if parsed.json {
		screens := make([]trail.Screen, 0, len(record.Screens))
		for _, number := range slices.Sorted(maps.Keys(record.Screens)) {
			screens = append(screens, record.Screens[number])
		}
		if record.Saved == nil {
			record.Saved = []trail.Step{}
		}
		return writeJSON(stdout, struct {
			trail.Record
			Screens []trail.Screen `json:"screens"`
		}{record, screens})
	}
	_, err = io.WriteString(stdout, sessionText(record))
	return err
}

func listTrail(dir string, asJSON bool, stdout io.Writer) error {
	sessions, err := trail.Sessions(dir)
	if err != nil {
		return err
	}
	off := trail.Off(dir)
	if asJSON {
		if sessions == nil {
			sessions = []trail.Summary{}
		}
		return writeJSON(stdout, struct {
			On       bool            `json:"on"`
			Folder   string          `json:"folder"`
			Sessions []trail.Summary `json:"sessions"`
		}{!off, dir, sessions})
	}
	if len(sessions) == 0 {
		fmt.Fprintln(stdout, "No sessions are saved.")
	}
	for _, summary := range sessions[:min(len(sessions), listedSessions)] {
		fmt.Fprintln(stdout, summaryLine(summary))
	}
	if more := len(sessions) - listedSessions; more > 0 {
		fmt.Fprintf(stdout, "%d more, older. To list them all: device trail --json\n", more)
	}
	if off {
		fmt.Fprintln(stdout, "The trail is off, so new sessions aren't saved. To turn it on: device trail on")
	}
	return nil
}

func count(number int, one, many string) string {
	if number == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", number, many)
}

func summaryLine(summary trail.Summary) string {
	line := fmt.Sprintf("%d  %s  %q  %s  %s  %s  %s", summary.Number, summary.Device, summary.Owner,
		summary.Started.Local().Format(startedForm), session.Span(time.Duration(summary.Seconds)*time.Second),
		count(summary.Steps, "step", "steps"), summary.Ended)
	if summary.Missing > 0 {
		line += fmt.Sprintf(", %d missing", summary.Missing)
	}
	if summary.StoppedAt > 0 {
		line += fmt.Sprintf(", not saved from step %d on: %s", summary.StoppedAt, stoppedReason(summary.Stopped))
	}
	return line
}

func stoppedReason(why string) string {
	switch why {
	case trail.StoppedFull:
		return fmt.Sprintf("its file reached the %d MB limit", trail.MaxSession>>20)
	case trail.StoppedOff:
		return "the trail was turned off"
	}
	return why
}

func sessionText(record trail.Record) string {
	var out strings.Builder
	fmt.Fprintln(&out, summaryLine(record.Summary))
	next := 1
	gap := func(until int) {
		switch {
		case until == next+1:
			fmt.Fprintf(&out, "MISSING: step %d wasn't saved\n", next)
		case until > next:
			fmt.Fprintf(&out, "MISSING: steps %d to %d weren't saved\n", next, until-1)
		}
	}
	for _, step := range record.Saved {
		gap(step.Number)
		next = step.Number + 1
		line := fmt.Sprintf("%3d  %5s  %s", step.Number, clock(step.Time.Sub(record.Started)), commandText(step))
		if step.FlowLine > 0 {
			line += fmt.Sprintf("  (flow, line %d)", step.FlowLine)
		}
		if touched := touchedText(step); touched != "" {
			line += "  " + touched
		}
		fmt.Fprintf(&out, "%s  (%s)\n", line, tookText(step.Milliseconds))
		lines := resultLines(record, step)
		if hidden := len(lines) - listedLines; hidden > 1 {
			lines = append(lines[:listedLines:listedLines], fmt.Sprintf("%d more lines: device trail %d %d", hidden, record.Number, step.Number))
		}
		for _, line := range lines {
			fmt.Fprintln(&out, resultIndent+line)
		}
	}
	if record.StoppedAt > 0 {
		gap(record.StoppedAt)
		fmt.Fprintf(&out, "Nothing was saved from step %d on: %s\n", record.StoppedAt, stoppedReason(record.Stopped))
	} else {
		gap(record.Steps + 1)
	}
	return out.String()
}

// clock is the time since the session's start, such as 0:07 or 1:02:03.
func clock(d time.Duration) string {
	seconds := int(max(d, 0).Seconds())
	if seconds < 3600 {
		return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

func tookText(milliseconds int64) string {
	if milliseconds < 1000 {
		return fmt.Sprintf("%d ms", milliseconds)
	}
	return fmt.Sprintf("%.1f s", float64(milliseconds)/1000)
}

var plainWord = regexp.MustCompile(`^[\w./:@%+=,-]+$`)

// word is an argument as it would be typed in a shell.
func word(text string) string {
	switch {
	case plainWord.MatchString(text):
		return text
	case strings.ContainsFunc(text, unicode.IsControl):
		return strconv.Quote(text)
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// commandText is the step's command as it was typed, with what isn't saved in angle brackets.
func commandText(step trail.Step) string {
	words := []string{step.Op}
	add := func(texts ...string) {
		for _, text := range texts {
			if text != "" {
				words = append(words, word(text))
			}
		}
	}
	ref := func() {
		switch {
		case step.Keyboard:
			words = append(words, "<a keyboard key>")
		case step.FlowLine > 0 && step.Ref == "" && (step.Op == "tap" || step.Op == "hold" || step.Op == "type"):
			words = append(words, "<a label that wasn't found>")
		default:
			add(step.Ref)
		}
	}
	flag := func(name, value string) {
		if value != "" {
			words = append(words, name, word(value))
		}
	}
	switch step.Op {
	case "record-start":
		words = []string{"record", "start"}
	case "record-stop":
		words = []string{"record", "stop"}
		add(step.Path)
	case "taps":
		switch {
		case step.Keyboard:
			words = append(words, "<keyboard keys>")
		case len(step.Taps) == 0:
			words = append(words, "<targets left out>")
		}
		for _, tap := range step.Taps {
			add(tap.Target)
		}
		if step.Gap != protocol.DefaultGap.String() {
			flag("--gap", step.Gap)
		}
		flag("--expect", step.Expect)
	case "type":
		ref()
		words = append(words, "<text>")
	case "wait":
		if step.Label == "" {
			words = append(words, "<left out>")
		}
		add(step.Label)
		if step.Contains {
			words = append(words, "--contains")
		}
		if step.Gone {
			words = append(words, "--gone")
		}
		switch {
		case step.HasValue == nil:
		case *step.HasValue == "":
			words = append(words, "--value", "<left out>")
		default:
			flag("--value", *step.HasValue)
		}
		if limit, err := time.ParseDuration(step.Timeout); err == nil && limit != protocol.DefaultWait {
			flag("--timeout", strconv.FormatFloat(limit.Seconds(), 'f', -1, 64))
		}
	case "logs":
		if last, err := time.ParseDuration(step.Last); err == nil && last != protocol.DefaultLogs {
			flag("--last", step.Last)
		}
	default:
		add(step.App, step.Direction)
		ref()
		add(step.Path, step.Filter, step.Setting, step.Value)
		flag("--expect", step.Expect)
		if step.Frames {
			words = append(words, "--frames")
		}
		flag("--trace", step.Trace)
	}
	return strings.Join(words, " ")
}

// touchedText is the element and the points that the step was about.
func touchedText(step trail.Step) string {
	var parts []string
	if step.Element != nil {
		parts = append(parts, elementName(*step.Element))
	}
	if len(step.Taps) > 0 {
		var names []string
		for _, tap := range step.Taps {
			names = append(names, elementName(tap.Element))
		}
		parts = append(parts, strings.Join(names, ", "))
	}
	if where := pointsText(step.Points); where != "" {
		parts = append(parts, where)
	}
	return strings.Join(parts, " ")
}

func elementName(element trail.Element) string {
	switch {
	case element.Label != "":
		return fmt.Sprintf("%s %q", element.Role, element.Label)
	case element.ID != "":
		return element.Role + " #" + element.ID
	case element.LeftOut:
		return element.Role + " (left out)"
	}
	return element.Role
}

func pointsText(points [][2]int) string {
	switch len(points) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("at %d,%d", points[0][0], points[0][1])
	}
	return fmt.Sprintf("from %d,%d to %d,%d", points[0][0], points[0][1], points[1][0], points[1][1])
}

// resultLines is what came of a step: what went wrong first, then what the screen did.
func resultLines(record trail.Record, step trail.Step) []string {
	var lines []string
	add := func(text string) {
		for line := range strings.Lines(text) {
			lines = append(lines, strings.TrimRight(line, "\r\n"))
		}
	}
	if step.Code != "" {
		failed := "FAILED " + step.Code
		if step.Message != "" {
			failed += ": " + step.Message
		}
		add(failed)
	}
	if step.Op == "type" {
		switch {
		case step.Characters != nil && step.Sent && step.Code != protocol.NotTyped:
			add("typed " + count(*step.Characters, "character", "characters"))
		case step.Characters != nil:
			add(count(*step.Characters, "character", "characters") + " to type")
		case step.Sent && step.Code != protocol.NotTyped:
			add("typed text, its length is left out")
		}
	}
	if step.FrameTimes != nil {
		add(step.FrameTimes.Lines())
	}
	if step.TapResult != nil {
		add(step.TapResult.Line())
	}
	if step.TraceResult != nil {
		add(step.TraceResult.Line())
	}
	if step.Size != nil && step.Code == "" {
		if step.Op == "react" {
			add(count(*step.Size, "component", "components") + ", not saved")
		} else {
			add(count(*step.Size, "byte", "bytes") + " of logs, not saved")
		}
	}
	add(step.Text)
	add(step.Note)
	if step.After > 0 {
		add(afterText(record, step))
	}
	if len(lines) == 0 {
		add("ok")
	}
	return lines
}

// afterText is what the screen printed by a step showed: the changes, or the first labels of a new one.
func afterText(record trail.Record, step trail.Step) string {
	after, ok := record.Screens[step.After]
	if !ok {
		return "the screen after it is missing from the file"
	}
	printed, known := record.Screens[step.Printed]
	switch {
	case step.Changes && known:
		return changesText(printed, after, step.Moved)
	case step.Changes:
		return "some of the screen changed, but the screen before it is missing from the file"
	case step.After == step.Printed:
		return "the same screen as last printed"
	case step.Op == "see" || step.Op == "wait":
		return "screen: " + labelsText(after)
	}
	return "new screen: " + labelsText(after)
}

func labelsText(screen trail.Screen) string {
	var labels []string
	for _, element := range screen.Elements {
		if element.Label != "" && len(labels) < listedLabels {
			labels = append(labels, strconv.Quote(element.Label))
		}
	}
	more := len(screen.Elements) - len(labels)
	switch {
	case len(screen.Elements) == 0:
		return "nothing readable on it"
	case len(labels) == 0:
		return count(more, "element", "elements") + " with no label"
	case more > 0:
		return strings.Join(labels, ", ") + fmt.Sprintf(" and %d more", more)
	}
	return strings.Join(labels, ", ")
}

// changesText is what changed between two saved screens, as device prints it. An element that
// stayed has the same ref on both.
func changesText(printed, after trail.Screen, moved bool) string {
	before := map[string]trail.Element{}
	for _, element := range printed.Elements {
		before[element.Ref] = element
	}
	changes := &protocol.Changes{Moved: moved}
	result := protocol.Result{Changes: changes}
	leftOut := map[string]bool{}
	for _, element := range after.Elements {
		result.Elements = append(result.Elements, element.Element)
		leftOut[element.Ref] = element.LeftOut
		was, stayed := before[element.Ref]
		if !stayed {
			changes.Added = append(changes.Added, element.Ref)
			continue
		}
		delete(before, element.Ref)
		if was.LeftOut || element.LeftOut {
			// Something that was left out didn't have to change.
			leftOut[element.Ref] = true
			was.Value = element.Value
			if was.Label == "" || element.Label == "" {
				was.Label = element.Label
			}
		}
		if was.Label == element.Label && was.Value == element.Value && was.Selected == element.Selected {
			changes.Unchanged++
			continue
		}
		changes.Changed = append(changes.Changed, protocol.Change{Ref: element.Ref, Label: was.Label, Value: was.Value, Selected: was.Selected})
	}
	for _, element := range printed.Elements {
		if _, gone := before[element.Ref]; gone {
			changes.Removed = append(changes.Removed, element.Element)
			leftOut[element.Ref] = element.LeftOut
		}
	}
	keyboard := ""
	switch {
	case after.Keyboard && !printed.Keyboard:
		keyboard = "+ the keyboard\n"
	case printed.Keyboard && !after.Keyboard:
		keyboard = "- the keyboard\n"
	}
	if len(changes.Added)+len(changes.Changed)+len(changes.Removed) == 0 && !moved && keyboard == "" {
		var unseen []string
		if slices.Contains(slices.Collect(maps.Values(leftOut)), true) {
			unseen = append(unseen, "a value that was left out")
		}
		if after.Keyboard {
			unseen = append(unseen, "the keyboard's keys")
		}
		if len(unseen) > 0 {
			return "no change, not counting " + strings.Join(unseen, " and ")
		}
		return "no change"
	}
	if len(changes.Added)+len(changes.Changed)+len(changes.Removed) == 0 && !moved {
		return keyboard + fmt.Sprintf("  %d unchanged", changes.Unchanged)
	}
	var out strings.Builder
	out.WriteString(keyboard)
	for line := range strings.Lines(changeLines(result)) {
		line = strings.TrimSuffix(line, "\n")
		// A line about an element is its sign and its ref.
		if fields := strings.Fields(line); line[0] != ' ' && len(fields) > 1 && leftOut[fields[1]] {
			line += leftOutMark
		}
		fmt.Fprintln(&out, line)
	}
	return out.String()
}

func showStep(record trail.Record, number int, asJSON bool, stdout io.Writer) error {
	index := slices.IndexFunc(record.Saved, func(step trail.Step) bool { return step.Number == number })
	if index < 0 {
		message := fmt.Sprintf("Session %d has no saved step %d.", record.Number, number)
		switch {
		case record.StoppedAt > 0 && number >= record.StoppedAt:
			message += fmt.Sprintf(" Nothing was saved from step %d on: %s.", record.StoppedAt, stoppedReason(record.Stopped))
		case number <= record.Steps:
			message += " That step couldn't be saved."
		default:
			message += fmt.Sprintf(" It has %s.", count(record.Steps, "step", "steps"))
		}
		return &session.Error{Code: "no_such_step", Message: message}
	}
	step := record.Saved[index]
	if asJSON {
		screen := func(number int) *trail.Screen {
			if found, ok := record.Screens[number]; ok {
				return &found
			}
			return nil
		}
		return writeJSON(stdout, struct {
			Session trail.Summary `json:"session"`
			Step    trail.Step    `json:"step"`
			Printed *trail.Screen `json:"printed"`
			Before  *trail.Screen `json:"before"`
			After   *trail.Screen `json:"after"`
		}{record.Summary, step, screen(step.Printed), screen(step.Before), screen(step.After)})
	}
	_, err := io.WriteString(stdout, stepText(record, step))
	return err
}

func stepText(record trail.Record, step trail.Step) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Step %d of session %d on %s, %s, %s after the start, took %s\n", step.Number, record.Number, record.Device,
		step.Time.Local().Format(stepForm), clock(step.Time.Sub(record.Started)), tookText(step.Milliseconds))
	fmt.Fprintln(&out, "Command:", commandText(step))
	if step.FlowLine > 0 {
		fmt.Fprintf(&out, "Part of a flow: line %d of its file\n", step.FlowLine)
	}
	if _, link := protocol.Scheme(step.App); link {
		fmt.Fprintln(&out, "  A link is saved without its query, fragment and login, so they may be missing here.")
	}
	for _, tap := range step.Taps {
		line := listedElement(tap.Element)
		if tap.X != 0 || tap.Y != 0 {
			line += "  " + pointsText([][2]int{{tap.X, tap.Y}})
		}
		fmt.Fprintln(&out, "Element:", line)
	}
	switch {
	case step.Op == "taps" && step.Keyboard:
		fmt.Fprintln(&out, "Elements: keys of the software keyboard. Which ones, and how many, is never saved.")
	case step.Op == "taps" && len(step.Taps) == 0:
		fmt.Fprintln(&out, "Elements: left out, because a target wasn't found on the last printed screen and could be part of a text.")
	case step.Keyboard:
		fmt.Fprintln(&out, "Element: a key of the software keyboard. Which one is never saved.")
	case step.Element != nil:
		line := listedElement(*step.Element)
		if step.Element.Width > 0 {
			line += fmt.Sprintf("  at %d,%d, %d wide, %d high", step.Element.X, step.Element.Y, step.Element.Width, step.Element.Height)
		}
		fmt.Fprintln(&out, "Element:", line)
	case step.Ref != "":
		fmt.Fprintf(&out, "Element: %s wasn't on the last printed screen\n", step.Ref)
	}
	if acts(step.Op) {
		sent := "no"
		if step.Sent {
			sent = "yes"
			if where := pointsText(step.Points); where != "" {
				sent += ", " + where
			}
		}
		fmt.Fprintln(&out, "Sent to the device:", sent)
	}
	fmt.Fprintln(&out, "Result:")
	for _, line := range resultLines(record, step) {
		fmt.Fprintln(&out, screenIndent+line)
	}
	if step.Code != "" && step.Message == "" {
		fmt.Fprintln(&out, screenIndent+"The message was left out, because it could repeat something that is never saved.")
	}
	writeScreen(&out, record, "Screen as last printed", step.Printed, 0, 0)
	writeScreen(&out, record, "Screen as read just before", step.Before, step.Printed, 0)
	writeScreen(&out, record, "Screen after", step.After, step.Printed, step.Before)
	return out.String()
}

// acts reports whether an operation does something to the device, instead of only reading it.
func acts(op string) bool {
	return !slices.Contains([]string{"see", "wait", "shot", "logs", "perf", "react", "record-start", "record-stop"}, op)
}

// writeScreen writes a saved screen, unless it is one of the two that came before it in the step.
func writeScreen(out io.Writer, record trail.Record, title string, number, printed, before int) {
	screen, ok := record.Screens[number]
	switch {
	case number == 0:
		fmt.Fprintln(out, title+": not read")
		return
	case !ok:
		fmt.Fprintln(out, title+": missing from the file")
		return
	case number == printed:
		fmt.Fprintln(out, title+": the same as printed")
		return
	case number == before:
		fmt.Fprintln(out, title+": the same as read just before")
		return
	}
	if name := cmp.Or(screen.App, screen.Window); name != "" {
		title += " (" + name + ")"
	}
	fmt.Fprintln(out, title+":")
	if len(screen.Elements) == 0 {
		fmt.Fprintln(out, screenIndent+"(nothing readable on screen)")
	}
	for _, element := range screen.Elements {
		fmt.Fprintln(out, screenIndent+listedElement(element))
	}
	if screen.Keyboard {
		fmt.Fprintln(out, screenIndent+"The keyboard was up. Its keys are never saved.")
	}
}

func listedElement(element trail.Element) string {
	if element.Ref == "" {
		// A screen that was never printed has no refs.
		element.Ref = "-"
	}
	line := elementLine(element.Element)
	if element.LeftOut {
		line += leftOutMark
	}
	return line
}
