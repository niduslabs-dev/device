package protocol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Check is something that a screen can be checked for. The zero options ask for an element with
// exactly this label.
type Check struct {
	Label string
	// Contains asks for a label or value with Label somewhere in it.
	Contains bool
	// Gone asks for a screen without what the rest of the check describes.
	Gone bool
	// Value asks for an element with this label that has exactly this value.
	Value string
}

// Check returns what a wait waits for.
func (r Request) Check() Check {
	return Check{Label: r.Label, Contains: r.Contains, Gone: r.Gone, Value: r.HasValue}
}

func (c Check) validate() error {
	if strings.TrimSpace(c.Label) == "" {
		return errors.New("wait requires a label")
	}
	if c.Value != "" && (c.Gone || c.Contains) {
		return errors.New("--value can't be combined with --gone or --contains")
	}
	return nil
}

// plain reports whether the check is only for a label.
func (c Check) plain() bool { return !c.Contains && !c.Gone && c.Value == "" }

const (
	// listedValues is how many different values a message names, and listedLength how much of each.
	listedValues = 3
	listedLength = 80
)

// noBreakSpaces look like a space in amounts and dates, and nobody types them.
var noBreakSpaces = strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\u2007", " ")

// oneLine is a text with any run of spaces and line breaks as one space, the way labels are printed.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// In reports whether the text of a Contains check is somewhere in a label or value.
func (c Check) In(text string) bool { return strings.Contains(oneLine(text), oneLine(c.Label)) }

// find returns the elements that the check describes, whether they are to be there or gone. private
// is set when it asks for the value of a password field. Except for a plain label, it looks at the
// screen as it is printed.
func (c Check) find(screen Result) (found []Element, private bool) {
	if c.plain() {
		return visibleLabels(screen, c.Label), false
	}
	label := oneLine(c.Label)
	for _, element := range compact(screen.Elements) {
		secret := isSecret(element, screen.Elements)
		if !c.Contains && element.Label != label {
			continue
		}
		// The keyboard's suggestions repeat typed text, and its keys have no values worth asking for.
		if (c.Contains || c.Value != "") && OnKeyboard(element, screen.Elements, screen.FrameUnit) {
			continue
		}
		matches := true
		switch {
		case c.Contains:
			matches = hasName(element, screen.Elements) && c.In(element.Label) || !secret && c.In(element.Value)
		case c.Value != "" && secret:
			private, matches = true, false
		case c.Value != "":
			matches = noBreakSpaces.Replace(element.Value) == noBreakSpaces.Replace(c.Value)
		}
		if matches {
			found = append(found, element)
		}
	}
	return found, private
}

// isSecret reports whether the element is or may be a password field, or is inside one.
func isSecret(element Element, raw []Element) bool {
	return element.Private() || slices.ContainsFunc(raw, func(field Element) bool { return field.Private() && field.contains(element) })
}

// hasName reports whether the element's label is a name. What is secret and isn't a field has its text there.
func hasName(element Element, raw []Element) bool {
	return !isSecret(element, raw) || element.Private() && isField(roleName(element.Role))
}

// missed says in one line what was on the last screen instead. front is the app the wait is about.
func (c Check) missed(last Result, front string, timeout time.Duration) string {
	found, _ := c.find(last)
	switch {
	case c.Gone && len(found) > 0:
		return fmt.Sprintf("%q is still on screen after %s.", c.Label, timeout)
	case c.Gone:
		if why := cannotTell(last, front); why != "" {
			return fmt.Sprintf("Could not tell within %s whether %q is gone: %s.", timeout, c.Label, why)
		}
		return fmt.Sprintf("%q was not gone for long enough to be sure within %s.", c.Label, timeout)
	case c.Contains:
		return fmt.Sprintf("Nothing on screen contained %q within %s.", c.Label, timeout)
	case c.Value != "":
		return c.otherValues(last, timeout)
	}
	return fmt.Sprintf("%q did not appear within %s. Nothing was sent.", c.Label, timeout)
}

// otherValues names the values that the labelled elements have instead. It is never asked about a
// screen where a password field has the label: await has refused that one.
func (c Check) otherValues(last Result, timeout time.Duration) string {
	labelled := false
	var values []string
	for _, element := range compact(last.Elements) {
		if element.Label != oneLine(c.Label) || OnKeyboard(element, last.Elements, last.FrameUnit) {
			continue
		}
		labelled = true
		if value := quoted(element.Value); element.Value != "" && !slices.Contains(values, value) {
			values = append(values, value)
		}
	}
	if !labelled {
		return fmt.Sprintf("%q is not on screen after %s.", c.Label, timeout)
	}
	if len(values) == 0 {
		return fmt.Sprintf("%q has no value, not %s, after %s.", c.Label, quoted(c.Value), timeout)
	}
	return fmt.Sprintf("%q is %s, not %s, after %s.", c.Label, listed(values), quoted(c.Value), timeout)
}

// listed joins up to listedValues quoted texts, and says how many more there are.
func listed(values []string) string {
	if more := len(values) - listedValues; more > 0 {
		values = append(slices.Clone(values[:listedValues]), fmt.Sprintf("%d more", more))
	}
	end := len(values) - 1
	if end < 1 {
		return strings.Join(values, "")
	}
	return strings.Join(values[:end], ", ") + " and " + values[end]
}

func quoted(value string) string {
	runes := []rune(noBreakSpaces.Replace(value))
	if len(runes) > listedLength {
		runes = append(runes[:listedLength], '…')
	}
	return strconv.Quote(string(runes))
}

// cannotTell says why a screen without an element doesn't mean that it is gone, or nothing if it does.
func cannotTell(screen Result, front string) string {
	switch {
	case showsDialog(screen):
		return "a system dialog is in front"
	case screen.Foreign || front != "" && screen.App != "" && screen.App != front:
		return "another app is in front"
	case len(compact(screen.Elements)) == 0:
		return "nothing on the screen could be read"
	}
	return ""
}

// awaitGone reads the screen until the check's elements have been gone for settleQuiet, in every
// read of that time. It then gives the rest of the screen until expectCap to hold still too.
func (e *Executor) awaitGone(ctx context.Context, previous printed, check Check, timeout time.Duration, code string) Response {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	front := ""
	if !previous.screen.Foreign && !showsDialog(previous.screen) {
		front = previous.screen.App
	}
	var last Result
	var goneSince, sameSince time.Time
	var readErr error
	read, sure := false, false
	_, quick := e.Backend.(Watcher)
	for ctx.Err() == nil {
		readStart := time.Now()
		screen, err := e.Backend.Call(ctx, Command{Op: "snapshot", Quick: quick, Idle: true})
		switch {
		case err == nil:
			same := read && sameElements(screen.Elements, last.Elements)
			last, read, readErr = screen, true, nil
			if front == "" && !screen.Foreign && !showsDialog(screen) {
				front = screen.App
			}
			if found, _ := check.find(screen); len(found) > 0 || cannotTell(screen, front) != "" {
				goneSince, sure = time.Time{}, false
				break
			}
			if goneSince.IsZero() {
				goneSince, sameSince = time.Now(), time.Now()
				break
			}
			if !same {
				sameSince = time.Now()
			}
			sure = readStart.Sub(goneSince) >= settleQuiet
			if sure && (readStart.Sub(sameSince) >= settleQuiet || readStart.Sub(goneSince) >= expectCap) {
				return Response{Result: e.publish(screen, previous, "")}
			}
		case ctx.Err() == nil:
			readErr = err
			goneSince, sure = time.Time{}, false
		}
		if errors.Is(err, ErrBackendStopped) {
			break
		}
		limit := changeWait
		if !goneSince.IsZero() {
			limit = min(limit, settleQuiet-time.Since(sameSince))
		}
		e.pause(ctx, limit)
	}
	if sure {
		return Response{Result: e.publish(last, previous, "")}
	}
	message := check.missed(last, front, timeout)
	if readErr != nil {
		message = fmt.Sprintf("Could not tell within %s whether %q is gone.", timeout, check.Label)
		if read {
			message += fmt.Sprintf(" The screen could not be read again: %v. This is the last one that could be read.", readErr)
		}
	}
	return e.unmet(previous, last, read, readErr, code, message)
}

// unmet is the failure of a check that didn't come true, with the last screen that was read.
func (e *Executor) unmet(previous printed, last Result, read bool, readErr error, code, message string) Response {
	response := failure(code, "%s", message)
	if read {
		response.Result = full(e.publish(last, previous, ""))
	} else if readErr != nil {
		response.Failure.Message += fmt.Sprintf(" The screen could not be read: %v", readErr)
	}
	return response
}
