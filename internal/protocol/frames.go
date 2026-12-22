package protocol

import (
	"fmt"
	"strings"
	"time"
)

// measuredTapTimeout is how long a tap with --frames or --trace may take: starting the trace, the
// tap, the quiet window after it, reading the frame times and saving the trace. With the reads
// around it, it must stay under the session's response timeout.
const measuredTapTimeout = 65 * time.Second

// Trace is the trace of a tap with --trace. The tap was sent even when there is no trace.
type Trace struct {
	Path        string `json:"path,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
}

// Line is the trace as it is printed above the screen.
func (t Trace) Line() string {
	if t.Unavailable != "" {
		return "trace    not saved: " + t.Unavailable + "\n"
	}
	return "trace    " + t.Path + "\n"
}

// Frames is how long the opened app took for each frame after a tap. Times are in milliseconds,
// and the ones ending in AtMS count from the tap.
type Frames struct {
	App string `json:"app"`
	// Unavailable says why there are no numbers. The tap was still sent.
	Unavailable string `json:"unavailable,omitempty"`
	WindowMS    int64  `json:"window_ms,omitempty"`
	// RefreshHz is the display's rate at the end of the window. It is zero if it couldn't be read.
	RefreshHz float64 `json:"refresh_hz,omitempty"`
	Drawn     int     `json:"drawn"`
	// Late is how many of the drawn frames missed the deadline that Android gave them. NoDeadline is
	// how many had none, so whether those were late is not known.
	Late       int `json:"late"`
	NoDeadline int `json:"no_deadline,omitempty"`
	// LongestMS counts from when the frame was due, LongestAt, so it has the wait for a busy main thread.
	LongestMS float64 `json:"longest_ms,omitempty"`
	LongestAt float64 `json:"longest_at_ms,omitempty"`
	// LongestWaitMS is the part of LongestMS before the app started on the frame. It is left out if
	// it isn't known.
	LongestWaitMS float64 `json:"longest_wait_ms,omitempty"`
	FirstAt       float64 `json:"first_at_ms,omitempty"`
	// LastAt is when the last frame finished.
	LastAt float64 `json:"last_at_ms,omitempty"`
	// Early is the frames already under way at the tap, and Marked the ones Android marks as not
	// normal, such as the first of a window. Neither is in the counts above.
	Early         int     `json:"early,omitempty"`
	EarlyLongest  float64 `json:"early_longest_ms,omitempty"`
	Marked        int     `json:"marked,omitempty"`
	MarkedLongest float64 `json:"marked_longest_ms,omitempty"`
	Unfinished    int     `json:"unfinished,omitempty"`
	// Lost is set when Android had already dropped some of the window's first frames.
	Lost bool `json:"lost,omitempty"`
}

const millisPerSecond = 1000.0

// leastWaitMS is the shortest wait that is printed. An idle app also takes a moment to start a frame.
const leastWaitMS = 2.0

func plural(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

// Lines is the report as it is printed above the screen.
func (f Frames) Lines() string {
	if f.Unavailable != "" {
		return "frames   not available: " + f.Unavailable + "\n"
	}
	var out strings.Builder
	window := fmt.Sprintf("%.1f s after the tap", float64(f.WindowMS)/millisPerSecond)
	if f.Drawn == 0 {
		fmt.Fprintf(&out, "frames   %s started and finished no countable frame in the %s\n", f.App, window)
		out.WriteString("         Either nothing was drawn, or the app was blocked before it could start a frame.\n")
	} else {
		late := fmt.Sprintf("%d late", f.Late)
		if f.NoDeadline == f.Drawn {
			late = "late ones unknown"
		}
		if f.RefreshHz > 0 {
			late += fmt.Sprintf(" (display at %.0f Hz when read)", f.RefreshHz)
		}
		fmt.Fprintf(&out, "frames   %d drawn by %s in the %s, %s\n", f.Drawn, f.App, window, late)
		fmt.Fprintf(&out, "longest  %.1f ms from when it was due, %.0f ms after the tap", f.LongestMS, f.LongestAt)
		if f.LongestWaitMS >= leastWaitMS {
			fmt.Fprintf(&out, ". The app was busy for %.1f ms of it before starting.", f.LongestWaitMS)
		}
		out.WriteString("\n")
		fmt.Fprintf(&out, "         first frame was due at %.0f ms, last finished at %.0f ms. A freeze between frames is not counted as a slow frame.\n", f.FirstAt, f.LastAt)
	}
	if f.NoDeadline > 0 {
		fmt.Fprintf(&out, "         Android gave no usable deadline for %s, so whether they were late is unknown\n", plural(f.NoDeadline, "frame", "frames"))
	}
	if f.Early > 0 {
		fmt.Fprintf(&out, "         not counted: %s started before the tap (longest %.1f ms)\n", plural(f.Early, "frame that", "frames that"), f.EarlyLongest)
	}
	if f.Marked > 0 {
		fmt.Fprintf(&out, "         not counted: %s Android marks as not normal, such as a window's first (longest %.1f ms)\n", plural(f.Marked, "frame", "frames"), f.MarkedLongest)
	}
	if f.Unfinished > 0 {
		fmt.Fprintf(&out, "         not counted: %s still not finished when the times were read\n", plural(f.Unfinished, "frame", "frames"))
	}
	if f.Lost {
		out.WriteString("         incomplete: a window drew more frames than Android keeps, so the first ones after the tap are missing\n")
	}
	return out.String()
}
