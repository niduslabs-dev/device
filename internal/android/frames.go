package android

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/recorder"
)

const (
	// frameWindow is how long after the tap nothing is read from the screen. An app that draws all
	// the time at 60 Hz fits it in the frames Android keeps, with room for the time a read takes.
	frameWindow = 1800 * time.Millisecond
	// frameListSize is how many frames Android keeps for each window (JankTracker.h).
	frameListSize = 120
	// frameReadTimeout covers two reads that each wait 5 s for an app whose main thread is busy.
	frameReadTimeout   = 12 * time.Second
	refreshRateTimeout = 2 * time.Second
	// skippedFrame is the bit in Flags of a frame that drew nothing (FrameInfo.h).
	skippedFrame = 1 << 3
)

// frameScript prints the app's frame list twice. Android asks the app's main thread for it, so the
// first read waits for a freeze to end, and the second then has the frame the freeze held up.
const frameScript = `dumpsys gfxinfo %[1]s framestats
echo ` + secondRead + `
sleep 0.1
dumpsys gfxinfo %[1]s framestats`

const (
	secondRead    = "nidus-second-read"
	frameListMark = "---PROFILEDATA---"
	noAnswer      = "Failure while dumping the app"
)

// measuredTap taps, leaves the app alone for frameWindow and then reads how long its frames took, if
// asked. If asked for a trace, it records one around the tap. Once the touch is sent, a failure to
// measure is part of the result and not an error.
func (a *androidBackend) measuredTap(ctx context.Context, r protocol.Command) (protocol.Result, error) {
	if a.app == "" {
		return protocol.Result{}, fmt.Errorf("%w: --frames and --trace measure the opened app, so open one first", protocol.ErrNotSent)
	}
	var err error
	var trace *recorder.Recording
	if r.Trace != "" {
		if trace, err = a.startTrace(ctx, r.Trace); err != nil {
			return protocol.Result{}, fmt.Errorf("%w: the trace did not start: %w", protocol.ErrNotSent, err)
		}
	}
	tapCtx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	answer, err := a.helper.input(tapCtx, fmt.Sprintf("timed-tap %d %d", r.X, r.Y))
	if err != nil {
		if trace != nil {
			trace.Discard(traceStopWait)
		}
		return protocol.Result{}, err
	}
	kind, touched, _ := strings.Cut(string(answer), " ")
	result := protocol.Result{Inert: kind == "inert"}
	timer := time.NewTimer(frameWindow)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	// The frames are read first: Android keeps only the latest ones, and saving a trace takes long.
	if r.Frames {
		// The rate is only for the person to read, so the report does without it if it must.
		rate, _ := a.refreshRate(ctx)
		frames, err := a.framesAfter(ctx, touched)
		if err != nil {
			frames = protocol.Frames{Unavailable: err.Error()}
		}
		frames.App = a.app
		frames.RefreshHz = rate
		result.Frames = &frames
	}
	if trace != nil {
		result.Trace = &protocol.Trace{Path: r.Trace}
		if err := saveTrace(trace, r.Trace); err != nil {
			result.Trace = &protocol.Trace{Unavailable: err.Error()}
		}
	}
	return result, nil
}

func (a *androidBackend) refreshRate(ctx context.Context) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshRateTimeout)
	defer cancel()
	answer, err := a.helper.query(ctx, "refresh-rate")
	if err != nil {
		return 0, err
	}
	rate, err := strconv.ParseFloat(string(answer), 64)
	if err != nil || !(rate > 0) {
		return 0, fmt.Errorf("unexpected refresh rate %q", answer)
	}
	return rate, nil
}

// framesAfter reads the frames once the window is over. touched is the time of the touch in
// milliseconds of uptime, the clock that Android's frame times are nanoseconds of.
func (a *androidBackend) framesAfter(ctx context.Context, touched string) (protocol.Frames, error) {
	touchMS, err := strconv.ParseInt(touched, 10, 64)
	if err != nil {
		return protocol.Frames{}, errors.New("the helper did not say when it touched the screen")
	}
	readCtx, cancel := context.WithTimeout(ctx, frameReadTimeout)
	defer cancel()
	output, err := a.run(readCtx, "shell", fmt.Sprintf(frameScript, a.app))
	if err != nil {
		return protocol.Frames{}, fmt.Errorf("Android did not list the app's frames: %w", err)
	}
	return measureFrames(string(output), touchMS*int64(time.Millisecond))
}

// frame is one line of a frame list. Times are nanoseconds of uptime.
//
// began is when the app's main thread started on the frame, from HandleInputStart. Don't read
// FrameStartTime for it: Android 12 to 15 print that name above the frame interval (FrameInfo.cpp).
type frame struct{ flags, intended, synced, completed, deadline, drawn, began int64 }

// noDeadline is what Android writes when it doesn't know a frame's deadline.
const noDeadline = math.MaxInt64

// late reports whether the frame missed the deadline that Android gave it, by the test that
// Android's own jank count uses (JankTracker.cpp). Android has already moved the deadline of a frame
// that waited behind a late one. known is false when there is no usable deadline or end to compare.
func (f frame) late() (late, known bool) {
	if f.deadline <= f.intended || f.deadline == noDeadline || f.drawn <= f.intended {
		return false, false
	}
	return f.drawn >= f.deadline, true
}

// finished reports whether the frame has an end. A line is reused for new frames, so until then it
// can hold the end of an older one.
func (f frame) finished() bool { return f.completed >= f.synced && f.completed > f.intended }

func (f frame) took() int64 { return f.completed - f.intended }

// waited is how much of took passed before the app started on the frame. It is zero if not known.
func (f frame) waited() int64 {
	if f.began <= f.intended || f.began > f.completed {
		return 0
	}
	return f.began - f.intended
}

// frameWindowList is the frame list of one window of the app, such as an activity or a dialog.
type frameWindowList struct {
	name   string
	frames []frame
}

// lost reports whether the list is full of frames from after the touch, so that older ones, also
// from after the touch, may have been dropped from it.
func (w frameWindowList) lost(touch int64) bool {
	return len(w.frames) >= frameListSize && !slices.ContainsFunc(w.frames, func(f frame) bool { return f.intended <= touch })
}

// measureFrames reads frameScript's output for the frames of the window that began at touch.
func measureFrames(output string, touch int64) (protocol.Frames, error) {
	first, second, _ := strings.Cut(output, secondRead)
	if strings.Contains(second, noAnswer) {
		return protocol.Frames{}, errors.New("the app's main thread did not answer Android for 5 s, so it may still be frozen")
	}
	result := protocol.Frames{WindowMS: frameWindow.Milliseconds()}
	seen := map[string]bool{}
	// A frame is told apart by when it was due and when it was handed over for drawing. The later
	// read wins, because the frame may have finished in between.
	type key struct{ intended, synced int64 }
	all := map[key]frame{}
	for _, read := range []string{first, second} {
		windows, err := parseFrameLists(read)
		if err != nil {
			return protocol.Frames{}, err
		}
		for _, window := range windows {
			// A window that was in the first read has its earlier frames from there.
			result.Lost = result.Lost || !seen[window.name] && window.lost(touch)
			for _, f := range window.frames {
				all[key{f.intended, f.synced}] = f
			}
		}
		for _, window := range windows {
			seen[window.name] = true
		}
	}
	if len(seen) == 0 {
		return protocol.Frames{}, errors.New("Android listed no window of the app. It may not be running, or not draw with Android's own views")
	}
	const millisecond = float64(time.Millisecond)
	after := func(at int64) float64 { return float64(at-touch) / millisecond }
	end := touch + int64(frameWindow)
	for _, f := range all {
		took := float64(f.took()) / millisecond
		switch {
		case f.flags&skippedFrame != 0 || f.intended >= end:
		case !f.finished():
			if f.synced > touch {
				result.Unfinished++
			}
		case f.completed <= touch:
		case f.intended < touch:
			result.Early++
			result.EarlyLongest = max(result.EarlyLongest, took)
		case f.flags != 0:
			result.Marked++
			result.MarkedLongest = max(result.MarkedLongest, took)
		default:
			if result.Drawn == 0 || after(f.intended) < result.FirstAt {
				result.FirstAt = after(f.intended)
			}
			result.Drawn++
			result.LastAt = max(result.LastAt, after(f.completed))
			switch late, known := f.late(); {
			case !known:
				result.NoDeadline++
			case late:
				result.Late++
			}
			if took > result.LongestMS {
				result.LongestMS, result.LongestAt = took, after(f.intended)
				result.LongestWaitMS = float64(f.waited()) / millisecond
			}
		}
	}
	return result, nil
}

// parseFrameLists reads each window's frames from dumpsys gfxinfo framestats. The columns differ
// between Android versions, so they are found by the names in each list's first line.
func parseFrameLists(output string) ([]frameWindowList, error) {
	var windows []frameWindowList
	name, inside := "", false
	var columns []int
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == frameListMark:
			inside = !inside
			columns = nil
			if inside {
				windows = append(windows, frameWindowList{name: name})
			}
		case !inside:
			// Each window's part begins with its name, such as "app/app.Main (visibility=0)".
			if window, _, found := strings.Cut(line, " (visibility="); found {
				name = window
			}
		case columns == nil:
			names := strings.Split(line, ",")
			for _, wanted := range []string{"Flags", "IntendedVsync", "SyncStart", "FrameCompleted"} {
				column := slices.Index(names, wanted)
				if column < 0 {
					return nil, fmt.Errorf("Android's frame list has no %s column", wanted)
				}
				columns = append(columns, column)
			}
			// Without these a frame still has its time, but not whether it was late or how long it waited.
			columns = append(columns, slices.Index(names, "FrameDeadline"), slices.Index(names, "GpuCompleted"), slices.Index(names, "HandleInputStart"))
		default:
			if f, ok := parseFrame(strings.Split(line, ","), columns); ok {
				window := &windows[len(windows)-1]
				window.frames = append(window.frames, f)
			}
		}
	}
	return windows, nil
}

func parseFrame(fields []string, columns []int) (frame, bool) {
	var values [7]int64
	for index, column := range columns {
		if column < 0 {
			continue
		}
		if column >= len(fields) {
			return frame{}, false
		}
		value, err := strconv.ParseInt(fields[column], 10, 64)
		if err != nil {
			return frame{}, false
		}
		values[index] = value
	}
	return frame{flags: values[0], intended: values[1], synced: values[2], completed: values[3], deadline: values[4], drawn: values[5], began: values[6]}, true
}
