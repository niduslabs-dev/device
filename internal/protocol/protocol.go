package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	actionTimeout   = 10 * time.Second
	snapshotTimeout = 15 * time.Second
	OpenTimeout     = 60 * time.Second
	expectTimeout   = 10 * time.Second
	settleTimeout   = 5 * time.Second
	pollInterval    = 150 * time.Millisecond
	// unchangedWait is how long a screen must look like it did before an action to count as settled.
	unchangedWait = time.Second
)

var (
	ErrUnsupported    = errors.New("not supported yet")
	ErrNotSent        = errors.New("nothing was sent")
	ErrBackendStopped = errors.New("end this session with done and reserve again")
)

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
}

// Command is one operation for a backend: open, tap, fill, scroll, back, snapshot or screenshot.
// Its errors mean the outcome is unknown unless they wrap ErrNotSent, ErrUnsupported or ErrBackendStopped.
type Command struct {
	Op        string `json:"op"`
	App       string `json:"app,omitempty"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Text      string `json:"text,omitempty"`
	Direction string `json:"direction,omitempty"`
	Path      string `json:"path,omitempty"`
}

type Element struct {
	Ref    string `json:"ref,omitempty"`
	Role   string `json:"role"`
	Label  string `json:"label"`
	Value  string `json:"value,omitempty"`
	ID     string `json:"id,omitempty"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type Result struct {
	Elements  []Element `json:"elements,omitempty"`
	FrameUnit string    `json:"frame_unit,omitempty"`
	Path      string    `json:"path,omitempty"`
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

func (r Request) Validate() error {
	switch r.Op {
	case "open":
		if strings.TrimSpace(r.App) == "" {
			return errors.New("open requires an app identifier")
		}
	case "tap", "type":
		if r.Ref == "" {
			return fmt.Errorf("%s requires a ref", r.Op)
		}
	case "scroll":
		if r.Direction != "up" && r.Direction != "down" {
			return errors.New("scroll takes up or down")
		}
	case "shot":
		if strings.TrimSpace(r.Path) == "" {
			return errors.New("shot requires a path")
		}
	case "see", "back":
	default:
		return fmt.Errorf("unknown operation %q", r.Op)
	}
	if r.Expect != "" && r.Op != "tap" {
		return errors.New("--expect is only supported for tap")
	}
	return nil
}

func (e Element) hasVisibleRect() bool {
	return e.X >= 0 && e.Y >= 0 && e.Width > 0 && e.Height > 0 &&
		e.X <= math.MaxInt-e.Width && e.Y <= math.MaxInt-e.Height
}

func hasVisibleLabel(result Result, label string) bool {
	for _, element := range result.Elements {
		if element.Label == label && element.hasVisibleRect() {
			return true
		}
	}
	return false
}

// Executor runs requests against a backend and owns the refs of the last published screen.
// Calls must be serialized.
type Executor struct {
	Backend Backend
	// screen is the last published screen as the backend read it, and published the elements shown with refs.
	screen    Result
	published []Element
	lastRef   int
}

// publish gives the useful elements of a screen new refs. Ref numbers are never reused in a session.
func (e *Executor) publish(screen Result) Result {
	elements := compact(screen.Elements)
	for index := range elements {
		e.lastRef++
		elements[index].Ref = fmt.Sprintf("e%d", e.lastRef)
	}
	e.screen, e.published = screen, elements
	return Result{Elements: elements, FrameUnit: screen.FrameUnit}
}

func (e *Executor) forget() { e.screen, e.published = Result{}, nil }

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

func (e *Executor) Execute(ctx context.Context, request Request) Response {
	command := Command{Op: request.Op, App: request.App, Text: request.Text, Direction: request.Direction, Path: request.Path}
	switch request.Op {
	case "see":
		e.forget()
		readCtx, cancel := context.WithTimeout(ctx, snapshotTimeout)
		defer cancel()
		screen, err := e.Backend.Call(readCtx, Command{Op: "snapshot"})
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: e.publish(screen)}
	case "shot":
		command.Op = "screenshot"
		shotCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		defer cancel()
		result, err := e.Backend.Call(shotCtx, command)
		if err != nil {
			return readFailure(err)
		}
		return Response{Result: result}
	case "tap", "type":
		element, ok := e.resolve(request.Ref)
		if !ok {
			return failure("stale_ref", "%s is not on the last printed screen, so nothing was sent. Run see for current refs.", request.Ref)
		}
		if request.Expect != "" && hasVisibleLabel(e.screen, request.Expect) {
			return failure("expect_already_visible", "%q is already on screen, so nothing was sent. Expect a label that appears after the tap.", request.Expect)
		}
		command.X = element.X + element.Width/2
		command.Y = element.Y + element.Height/2
		if request.Op == "type" {
			command.Op = "fill"
		}
	}

	timeout := actionTimeout
	if request.Op == "open" {
		timeout = OpenTimeout
	}
	before := e.screen
	actionCtx, cancel := context.WithTimeout(ctx, timeout)
	_, err := e.Backend.Call(actionCtx, command)
	cancel()
	switch {
	case err == nil:
	case errors.Is(err, ErrUnsupported):
		return failure("unsupported", "%s is not supported yet on this platform. Nothing was sent.", request.Op)
	case errors.Is(err, ErrBackendStopped):
		e.forget()
		return failure("backend_stopped", "%v", err)
	case errors.Is(err, ErrNotSent):
		return failure("not_sent", "%v", err)
	default:
		e.forget()
		return failure("outcome_unknown", "%s may or may not have reached the device: %v\nRun see before trying again.", request.Op, err)
	}
	e.forget()
	if request.Expect != "" {
		return e.awaitLabel(ctx, request.Expect)
	}
	return e.settle(ctx, before)
}

func readFailure(err error) Response {
	switch {
	case errors.Is(err, ErrBackendStopped):
		return failure("backend_stopped", "%v", err)
	default:
		return failure("read_failed", "%v", err)
	}
}

func pause(ctx context.Context) {
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (e *Executor) awaitLabel(ctx context.Context, expected string) Response {
	ctx, cancel := context.WithTimeout(ctx, expectTimeout)
	defer cancel()
	var last Result
	var readErr error
	read := false
	for ctx.Err() == nil {
		screen, err := e.Backend.Call(ctx, Command{Op: "snapshot"})
		if err == nil {
			if hasVisibleLabel(screen, expected) {
				return Response{Result: e.publish(screen)}
			}
			last, read = screen, true
		} else if ctx.Err() == nil {
			readErr = err
			if errors.Is(err, ErrBackendStopped) {
				break
			}
		}
		pause(ctx)
	}
	response := failure("expect_not_seen", "The tap was sent, but %q did not appear.", expected)
	if read {
		response.Result = e.publish(last)
	} else if readErr != nil {
		response.Failure.Message += fmt.Sprintf(" The screen could not be read: %v", readErr)
	}
	return response
}

// settle reads the screen until two reads in a row match. A screen that still matches the one
// from before the action counts only after unchangedWait, because the action may not have shown yet.
func (e *Executor) settle(ctx context.Context, before Result) Response {
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	start := time.Now()
	var last Result
	var readErr error
	read := false
	for ctx.Err() == nil {
		screen, err := e.Backend.Call(ctx, Command{Op: "snapshot"})
		switch {
		case err == nil:
			stable := read && slices.Equal(screen.Elements, last.Elements)
			changed := !slices.Equal(screen.Elements, before.Elements)
			last, read = screen, true
			if stable && (changed || time.Since(start) >= unchangedWait) {
				return Response{Result: e.publish(screen)}
			}
		case ctx.Err() == nil:
			readErr = err
		}
		if errors.Is(err, ErrBackendStopped) {
			break
		}
		pause(ctx)
	}
	if read {
		return Response{Result: e.publish(last)}
	}
	if readErr == nil {
		readErr = ctx.Err()
	}
	return failure("screen_unread", "The action was sent, but the new screen could not be read: %v\nRun see.", readErr)
}
