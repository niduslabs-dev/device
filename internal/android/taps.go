package android

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"niduslabs.dev/device/internal/protocol"
)

// tapsMargin is what a run of taps needs besides its own length: the helper's checks before the first
// tap, and the time that a slow app may hold it up.
const tapsMargin = 8 * time.Second

// taps sends a run of taps in one request. The helper keeps the time and stops when the keys go.
func (a *androidBackend) taps(ctx context.Context, taps []protocol.TapPoint, gap time.Duration) (protocol.Result, error) {
	if len(taps) == 0 {
		return protocol.Result{}, fmt.Errorf("%w: there are no taps to send", protocol.ErrNotSent)
	}
	var request strings.Builder
	fmt.Fprintf(&request, "taps %d", gap.Milliseconds())
	for _, tap := range taps {
		if tap.X < 0 || tap.Y < 0 {
			return protocol.Result{}, fmt.Errorf("%w: tap coordinates must be non-negative", protocol.ErrNotSent)
		}
		if tap.Press != "" {
			// The characters go over the helper's stdin, never in a command line.
			key := "delete"
			if char, size := utf8.DecodeRuneInString(tap.Press); size == len(tap.Press) {
				key = strconv.Itoa(int(char))
			}
			fmt.Fprintf(&request, " 0,0,0,press,%s", key)
			continue
		}
		fmt.Fprintf(&request, " %d,%d,%d", tap.X, tap.Y, tap.Hold.Milliseconds())
		if tap.Key {
			request.WriteString(",key")
		}
	}
	length := protocol.TapsLength(taps, gap)
	if deadline, limited := ctx.Deadline(); limited && time.Until(deadline) < length+tapsMargin {
		return protocol.Result{}, fmt.Errorf("%w: these taps would take %s, and too little time is left for them", protocol.ErrNotSent, length)
	}
	answer, err := a.helper.input(ctx, request.String())
	if err != nil {
		return protocol.Result{}, err
	}
	return parseTaps(string(answer), len(taps))
}

// Keys reads the software keyboard's keys. The helper remembers them for the run of taps that follows.
func (a *androidBackend) Keys(ctx context.Context) (protocol.Keyboard, error) {
	answer, err := a.helper.query(ctx, "keys")
	if err != nil {
		return protocol.Keyboard{}, err
	}
	if string(answer) == "none" {
		return protocol.Keyboard{}, protocol.ErrNoKeyboard
	}
	field, tree, found := bytes.Cut(answer, []byte("\n"))
	if !found {
		return protocol.Keyboard{}, errors.New("the keyboard's keys are unusable")
	}
	keys, err := parseAndroidXML(tree)
	if err != nil {
		return protocol.Keyboard{}, errors.New("the keyboard's keys are unusable")
	}
	return protocol.Keyboard{Keys: keys, Editable: string(field) != "no-field", Letters: string(field) == "letters"}, nil
}

// parseTaps reads the helper's answer to a run of count taps.
func parseTaps(answer string, count int) (protocol.Result, error) {
	unreadable := errors.New("the Android helper's answer about the taps could not be read")
	lines := strings.SplitN(answer, "\n", 3)
	if len(lines) < 2 || lines[0] != "live" && lines[0] != "inert" {
		return protocol.Result{}, unreadable
	}
	var downs []time.Duration
	for _, field := range strings.Fields(lines[1]) {
		uptime, err := strconv.ParseInt(field, 10, 64)
		if err != nil {
			return protocol.Result{}, unreadable
		}
		downs = append(downs, time.Duration(uptime)*time.Millisecond)
	}
	stopped := len(lines) == 3
	if len(downs) == 0 || len(downs) > count || stopped != (len(downs) < count) {
		return protocol.Result{}, unreadable
	}
	result := protocol.Result{
		Inert:    lines[0] == "inert",
		TapsSent: protocol.TapsSent{Downs: func() []time.Duration { return downs }},
	}
	if stopped {
		result.TapsSent.StoppedAfter = len(downs)
		result.Note = fmt.Sprintf("The taps stopped because %s. The last ones sent may have landed on what replaced the keys.", strings.TrimSuffix(lines[2], "."))
	}
	return result, nil
}
