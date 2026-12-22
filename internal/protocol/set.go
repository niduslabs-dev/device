package protocol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	Appearance = "appearance"
	TextSize   = "text-size"

	// settingQuiet replaces settleQuiet after a setting changed, because an app can show an empty
	// screen while it starts its activity again. settingWait replaces unchangedWait.
	settingQuiet = 500 * time.Millisecond
	settingWait  = 2 * time.Second
)

// SettingValues are the values each setting takes, which every backend maps to its platform's.
var SettingValues = map[string][]string{
	Appearance: {"light", "dark"},
	TextSize:   {"small", "normal", "large", "accessibility"},
}

func validateSetting(name, value string) error {
	values, known := SettingValues[name]
	if !known {
		return errors.New("set takes appearance or text-size")
	}
	if !slices.Contains(values, value) {
		return fmt.Errorf("set %s takes %s", name, strings.Join(values, ", "))
	}
	return nil
}

func settingNote(name, value string) string {
	if name == Appearance {
		return "Appearance is " + value + " until done."
	}
	return "Text size is " + value + " until done."
}

// set changes a setting of the whole device, which the backend puts back when the session ends.
func (e *Executor) set(ctx context.Context, name, value string) Response {
	before, readErr := e.readBefore(ctx)
	setCtx, cancel := context.WithTimeout(ctx, actionTimeout)
	_, err := e.Backend.Call(setCtx, Command{Op: "set", Setting: name, Value: value})
	cancel()
	if err != nil {
		return e.actionFailure("set", err)
	}
	previous := e.last()
	e.forget()
	note := settingNote(name, value)
	if readErr != nil {
		// On iOS there is nothing to read before an app is opened.
		return Response{Result: Result{Text: note}}
	}
	if name == Appearance {
		note += " Colours don't show in this list. Use shot to see them."
	}
	response := e.settle(ctx, previous, "", before, settingQuiet, settingWait)
	response.Note = strings.TrimSuffix(note+"\n"+response.Note, "\n")
	return response
}
