package protocol

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

const (
	actionTimeout   = 10 * time.Second
	snapshotTimeout = 15 * time.Second
	OpenTimeout     = 60 * time.Second
	settleTimeout   = 10 * time.Second
	settleInterval  = 150 * time.Millisecond
)

var (
	ErrUnsupported    = errors.New("unsupported operation")
	ErrBackendStopped = errors.New("release this reservation and reserve again")
)

type Failure struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

// Executor runs requests against a backend and owns the refs of the last published snapshot.
// Calls must be serialized.
type Executor struct {
	Backend  Backend
	baseline Result
}

type Request struct {
	Op     string `json:"op"`
	App    string `json:"app,omitempty"`
	X      int    `json:"x,omitempty"`
	Y      int    `json:"y,omitempty"`
	Text   string `json:"text,omitempty"`
	Path   string `json:"path,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Expect string `json:"expect,omitempty"`
}

type Element struct {
	Label  string `json:"label"`
	ID     string `json:"id"`
	Role   string `json:"role"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Ref    string `json:"ref,omitempty"`
}

type Result struct {
	Elements  []Element `json:"elements"`
	FrameUnit string    `json:"frame_unit"`
	Path      string    `json:"path,omitempty"`
}

type Backend interface {
	Call(context.Context, Request) (Result, error)
	Close() error
}

func DecodeRequest(reader io.Reader) (Request, error) {
	var input struct {
		Request
		X *int `json:"x"`
		Y *int `json:"y"`
	}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return Request{}, fmt.Errorf("invalid JSON request: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Request{}, errors.New("send exactly one JSON request")
	}
	request := input.Request
	switch request.Op {
	case "open":
		if strings.TrimSpace(request.App) == "" {
			return Request{}, errors.New("open requires an app identifier")
		}
	case "tap", "fill":
		if request.Ref == "" {
			if input.X == nil || input.Y == nil || *input.X < 0 || *input.Y < 0 {
				return Request{}, errors.New("a coordinate action requires non-negative x and y")
			}
			request.X, request.Y = *input.X, *input.Y
		} else if input.X != nil || input.Y != nil {
			return Request{}, errors.New("a reference action takes only the ref for its location")
		}
		if request.Op == "tap" && request.Ref != "" && strings.TrimSpace(request.Expect) == "" {
			return Request{}, errors.New("a reference tap requires an exact expected label")
		}
	case "screenshot":
		if strings.TrimSpace(request.Path) == "" {
			return Request{}, errors.New("screenshot requires a path")
		}
	case "snapshot", "back":
	default:
		return Request{}, fmt.Errorf("unknown operation %q", request.Op)
	}
	if request.Expect != "" && (request.Op != "tap" || request.Ref == "") {
		return Request{}, errors.New("expect is only supported for a reference tap")
	}
	if request.Ref != "" && request.Op != "tap" && request.Op != "fill" {
		return Request{}, errors.New("ref is only supported for tap and fill")
	}
	return request, nil
}

func (e Element) hasVisibleRect() bool {
	return e.X >= 0 && e.Y >= 0 && e.Width > 0 && e.Height > 0 &&
		e.X <= math.MaxInt-e.Width && e.Y <= math.MaxInt-e.Height
}

func (r *Executor) Publish(result Result) Result {
	generation := rand.Text()
	for index, element := range result.Elements {
		result.Elements[index].Ref = ""
		if element.hasVisibleRect() {
			result.Elements[index].Ref = fmt.Sprintf("%s-%d", generation, index+1)
		}
	}
	r.baseline = result
	return result
}

func hasVisibleLabel(result Result, label string) bool {
	for _, element := range result.Elements {
		if element.Label == label && element.hasVisibleRect() {
			return true
		}
	}
	return false
}

func (r *Executor) resolve(ref string) (Element, bool) {
	for _, element := range r.baseline.Elements {
		if element.Ref == ref && element.hasVisibleRect() {
			return element, true
		}
	}
	return Element{}, false
}

func (r *Executor) Execute(ctx context.Context, request Request) (Result, *Failure) {
	if request.Ref != "" {
		element, ok := r.resolve(request.Ref)
		if !ok {
			return Result{}, &Failure{"stale_ref", "reference is stale or has no visible rectangle; take a fresh snapshot"}
		}
		if request.Expect != "" && hasVisibleLabel(r.baseline, request.Expect) {
			return Result{}, &Failure{"expect_already_visible", "expected label is already visible in the baseline snapshot; tap was withheld"}
		}
		request.X = element.X + element.Width/2
		request.Y = element.Y + element.Height/2
	}

	timeout := actionTimeout
	switch request.Op {
	case "snapshot":
		timeout = snapshotTimeout
	case "open":
		timeout = OpenTimeout
	}
	mutation := request.Op != "snapshot" && request.Op != "screenshot"
	if mutation || request.Op == "snapshot" {
		r.baseline = Result{}
	}
	backendRequest := request
	backendRequest.Ref, backendRequest.Expect = "", ""
	actionCtx, cancel := context.WithTimeout(ctx, timeout)
	result, err := r.Backend.Call(actionCtx, backendRequest)
	cancel()
	if err != nil {
		if errors.Is(err, ErrUnsupported) {
			return Result{}, &Failure{"unsupported", err.Error()}
		}
		if errors.Is(err, ErrBackendStopped) {
			return Result{}, &Failure{"backend_stopped", err.Error()}
		}
		if mutation {
			return Result{}, &Failure{"outcome_unknown", fmt.Sprintf("%s outcome unknown: %v", request.Op, err)}
		}
		return Result{}, &Failure{"backend_error", err.Error()}
	}
	if request.Op == "snapshot" {
		return r.Publish(result), nil
	}
	if request.Expect == "" {
		return result, nil
	}
	return r.observeTap(ctx, request.Expect)
}

func (r *Executor) observeTap(ctx context.Context, expected string) (Result, *Failure) {
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	var snapshotErr error
	for ctx.Err() == nil {
		snapshot, err := r.Backend.Call(ctx, Request{Op: "snapshot"})
		if err == nil && hasVisibleLabel(snapshot, expected) {
			return r.Publish(snapshot), nil
		}
		snapshotErr = err
		if errors.Is(err, ErrBackendStopped) {
			break
		}
		timer := time.NewTimer(settleInterval)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	message := fmt.Sprintf("tap sent; expected label %q was not observed", expected)
	if snapshotErr != nil {
		message += fmt.Sprintf(" (last snapshot: %v)", snapshotErr)
	}
	return Result{}, &Failure{"result_unseen", message}
}
