package protocol

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// measuredTap runs one tap with --frames against a backend whose screen shows Details after it.
func measuredTap(t *testing.T, request Request, acted Result, err error) (Response, []string) {
	t.Helper()
	var operations []string
	label := "Open"
	e := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		operations = append(operations, command.Op)
		if command.Op != "tap" {
			return fakeScreen(label), nil
		}
		if !command.Frames {
			t.Fatal("the backend was not asked for frames")
		}
		label = "Details"
		return acted, err
	}}}
	request.Op, request.Ref, request.Frames = "tap", see(t, e)[0].Ref, true
	return e.Execute(context.Background(), request), operations
}

func TestMeasuredTapReportsFramesWithTheScreen(t *testing.T) {
	frames := &Frames{App: "com.example.app", Drawn: 3}
	for _, expect := range []string{"", "Details"} {
		response, operations := measuredTap(t, Request{Expect: expect}, Result{Frames: frames}, nil)
		if response.Failure != nil || response.Frames != frames || response.Elements[0].Label != "Details" {
			t.Fatalf("expect %q: %+v", expect, response)
		}
		if strings.Count(strings.Join(operations, " "), "tap") != 1 {
			t.Fatalf("operations: %v", operations)
		}
	}
}

func TestMeasuredTapKeepsTheOutcomeWithoutTiming(t *testing.T) {
	response, _ := measuredTap(t, Request{}, Result{Frames: &Frames{Unavailable: "adb went away"}}, nil)
	if response.Failure != nil || response.Elements[0].Label != "Details" || response.Frames.Unavailable == "" {
		t.Fatalf("got %+v", response)
	}
}

func TestMeasuredTapOnAnotherPlatform(t *testing.T) {
	response, _ := measuredTap(t, Request{}, Result{}, ErrUnsupported)
	if response.Failure == nil || response.Failure.Code != "unsupported" || response.Failure.Message != "tap --frames and --trace work on Android only. Nothing was sent." {
		t.Fatalf("got %+v", response.Failure)
	}
}

// An old runner refuses a request with a field it doesn't know, so a plain tap must not carry one.
func TestFramesIsOnlySentWhenAsked(t *testing.T) {
	plain, _ := json.Marshal(Request{Op: "tap", Ref: "e1"})
	measured, _ := json.Marshal(Request{Op: "tap", Ref: "e1", Frames: true})
	if strings.Contains(string(plain), "frames") || strings.Contains(string(plain), "trace") || !strings.Contains(string(measured), `"frames":true`) {
		t.Fatalf("%s, %s", plain, measured)
	}
	if _, err := DecodeRequest(strings.NewReader(`{"op":"tap","ref":"e1","a_newer_field":true}`)); err == nil {
		t.Fatal("a runner accepted a field it doesn't know")
	}
	if err := (Request{Op: "hold", Ref: "e1", Frames: true}).Validate(); err == nil {
		t.Fatal("--frames was accepted for hold")
	}
	if err := (Request{Op: "hold", Ref: "e1", Trace: "/t"}).Validate(); err == nil {
		t.Fatal("--trace was accepted for hold")
	}
}

func TestMeasuredTapReportsItsTrace(t *testing.T) {
	trace := &Trace{Path: "/t.pftrace"}
	response, _ := measuredTap(t, Request{Trace: trace.Path}, Result{Frames: &Frames{}, Trace: trace}, nil)
	if response.Failure != nil || response.Trace != trace || response.Elements[0].Label != "Details" {
		t.Fatalf("got %+v", response)
	}
	if got := trace.Line() + (Trace{Unavailable: "no space"}).Line(); got != "trace    /t.pftrace\ntrace    not saved: no space\n" {
		t.Fatal(got)
	}
}

func TestFrameLines(t *testing.T) {
	got := Frames{App: "com.example.app", WindowMS: 1800, RefreshHz: 60, Drawn: 34, Late: 1, NoDeadline: 2, LongestMS: 85.3, LongestAt: 12, FirstAt: 4, LastAt: 412,
		Early: 1, EarlyLongest: 23, Marked: 2, MarkedLongest: 110.2, Unfinished: 1, Lost: true}.Lines()
	want := `frames   34 drawn by com.example.app in the 1.8 s after the tap, 1 late (display at 60 Hz when read)
longest  85.3 ms from when it was due, 12 ms after the tap
         first frame was due at 4 ms, last finished at 412 ms. A freeze between frames is not counted as a slow frame.
         Android gave no usable deadline for 2 frames, so whether they were late is unknown
         not counted: 1 frame that started before the tap (longest 23.0 ms)
         not counted: 2 frames Android marks as not normal, such as a window's first (longest 110.2 ms)
         not counted: 1 frame still not finished when the times were read
         incomplete: a window drew more frames than Android keeps, so the first ones after the tap are missing
`
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
	if got := (Frames{App: "a.b", WindowMS: 1800, Drawn: 2, NoDeadline: 2}).Lines(); !strings.Contains(got, "after the tap, late ones unknown\n") || strings.Contains(got, "0 late") {
		t.Fatalf("unknown reads as none late:\n%s", got)
	}
	if got := (Frames{App: "a.b", WindowMS: 1800, RefreshHz: 60}).Lines(); !strings.Contains(got, "or the app was blocked") {
		t.Fatalf("no frames reads as no freeze:\n%s", got)
	}
}

func TestLongestFrameLineSaysTheWait(t *testing.T) {
	const line = "longest  83.3 ms from when it was due, 212 ms after the tap"
	for wait, want := range map[float64]string{
		34:                line + ". The app was busy for 34.0 ms of it before starting.\n",
		leastWaitMS:       line + ". The app was busy for 2.0 ms of it before starting.\n",
		leastWaitMS - 0.1: line + "\n",
		0:                 line + "\n",
	} {
		frames := Frames{App: "a.b", WindowMS: 1800, Drawn: 2, LongestMS: 83.3, LongestAt: 212, LongestWaitMS: wait}
		if got := frames.Lines(); !strings.Contains(got, want) || strings.Contains(got, "busy") != (wait >= leastWaitMS) {
			t.Errorf("wait %v:\n%s", wait, got)
		}
		body, _ := json.Marshal(frames)
		if strings.Contains(string(body), "longest_wait_ms") != (wait > 0) {
			t.Errorf("wait %v: %s", wait, body)
		}
	}
}
