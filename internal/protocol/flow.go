package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// MaxFlowSteps and MaxFlowLength limit one flow.
	MaxFlowSteps  = 200
	MaxFlowLength = 10 * time.Minute
)

// FlowOps are the commands a flow can have.
var FlowOps = []string{"open", "relaunch", "stop", "tap", "taps", "hold", "type", "scroll", "swipe", "back", "home", "hide-keyboard", "wait", "shot", "set"}

// FlowStep is one line of a flow. Its tap, hold and type have a Label in place of a Ref. With Contains a
// tap or hold is for the one control that has the Label somewhere in its own, and with Beside a tap, hold
// or type is for the one that also has this text in its row.
type FlowStep struct {
	Line    int     `json:"line"`
	Request Request `json:"request"`
}

// Flow is the report of a flow.
type Flow struct {
	// Steps are the ones that ran. When the flow failed, the last one is the step that did.
	Steps        []FlowResult `json:"steps"`
	Milliseconds int64        `json:"ms"`
}

// FlowResult is what came of one step.
type FlowResult struct {
	Line int `json:"line"`
	// Step is the line as it can be shown, without the text of a type. The CLI fills it in.
	Step         string `json:"step,omitempty"`
	Milliseconds int64  `json:"ms"`
	Path         string `json:"path,omitempty"`
	Note         string `json:"note,omitempty"`
	Failed       bool   `json:"failed,omitempty"`
}

// flowRef is what a ref looks like. Refs don't survive between runs, so a flow can't use them.
var flowRef = regexp.MustCompile(`^e[0-9]+$`)

// ValidateStep checks one step of a flow. Its errors never hold text from the step.
func (r Request) ValidateStep() error {
	if !slices.Contains(FlowOps, r.Op) {
		return errors.New("a flow takes " + strings.Join(FlowOps, ", "))
	}
	if r.measured() {
		return errors.New("--frames and --trace don't work in a flow")
	}
	if r.Op == "swipe" && r.Ref != "" {
		return errors.New("in a flow swipe takes only a direction, because refs change between runs")
	}
	if r.Contains {
		switch r.Op {
		case "wait":
		case "tap", "hold":
			// The request's own check knows only the one of a wait.
			r.Contains = false
		default:
			return fmt.Errorf("in a flow --contains works for tap, hold and wait, not for %s", r.Op)
		}
	}
	if r.Beside != "" {
		if r.Op != "tap" && r.Op != "hold" && r.Op != "type" {
			return fmt.Errorf("in a flow --beside works for tap, hold and type, not for %s", r.Op)
		}
		if strings.TrimSpace(r.Beside) == "" {
			return errors.New("--beside needs a text")
		}
		// The request's own check refuses it, because it is only for a flow.
		r.Beside = ""
	}
	names := []string{r.Ref}
	switch r.Op {
	case "tap", "hold", "type":
		if r.Ref != "" || strings.TrimSpace(r.Label) == "" {
			return fmt.Errorf("in a flow %s takes a label", r.Op)
		}
		names = []string{r.Label}
		// The request's own check asks for a ref.
		r.Ref = r.Label
	case "taps":
		names = nil
		for _, word := range r.Targets {
			names = append(names, parseTapTarget(word).name)
		}
	}
	if slices.ContainsFunc(names, flowRef.MatchString) {
		return fmt.Errorf("in a flow %s takes labels, not refs such as e5, because refs change between runs", r.Op)
	}
	return r.Validate()
}

func validateFlow(steps []FlowStep) error {
	if len(steps) == 0 {
		return errors.New("the flow has no steps")
	}
	if len(steps) > MaxFlowSteps {
		return fmt.Errorf("a flow takes up to %d steps, and this one has %d", MaxFlowSteps, len(steps))
	}
	for _, step := range steps {
		if err := step.Request.ValidateStep(); err != nil {
			return fmt.Errorf("line %d: %w", step.Line, err)
		}
	}
	return nil
}
