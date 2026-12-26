// Package trail keeps a record of each session's steps on this computer.
//
// A session has one file, <state>/trail/<number>.jsonl. Its first line describes the session. A step
// is one line, written together with the screens it is the first to show. A file can end anywhere,
// so a reader skips a line that is cut short.
package trail

import (
	"path/filepath"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// Name is the word for the record in commands, messages and the folder's name.
const Name = "trail"

const (
	// Life is how long a file is kept after its last step, and MaxTotal how much all may take.
	Life     = 3 * 24 * time.Hour
	MaxTotal = 200 << 20
	// MaxSession is how large one session's file may grow. After that nothing more is saved in it.
	MaxSession = 50 << 20

	formatVersion = 1
	extension     = ".jsonl"
)

// Dir is the trail's folder in device's state directory.
func Dir(state string) string { return filepath.Join(state, Name) }

// Kinds of line. The kind is the first key of every line.
const (
	kindSession = "session"
	kindScreen  = "screen"
	kindStep    = "step"
	kindStopped = "stopped"
	kindEnd     = "end"
)

// Reasons to stop saving before the session ends.
const (
	StoppedFull = "full"
	StoppedOff  = "off"
)

// Session describes the session a file belongs to. It has no session id, which would give access.
type Session struct {
	Kind    string    `json:"k"`
	Format  int       `json:"format"`
	Number  int       `json:"number"`
	Device  string    `json:"device"`
	Owner   string    `json:"owner"`
	Version string    `json:"version"`
	Started time.Time `json:"started"`
}

// Screen is a saved screen. Number is what steps call it.
type Screen struct {
	Kind   string `json:"k"`
	Number int    `json:"n"`
	App    string `json:"app,omitempty"`
	Window string `json:"window,omitempty"`
	// Keyboard is set when the software keyboard was up. Its keys are never saved.
	Keyboard bool      `json:"keyboard,omitempty"`
	Elements []Element `json:"elements"`
}

// Element is a saved element. LeftOut is set when its value is or could be a password.
type Element struct {
	protocol.Element
	LeftOut bool `json:"left_out,omitempty"`
}

// Step is one saved call.
type Step struct {
	Kind   string    `json:"k"`
	Number int       `json:"n"`
	Time   time.Time `json:"time"`
	// Milliseconds is how long the call took.
	Milliseconds int64  `json:"ms"`
	Op           string `json:"op"`
	// FlowLine is the step's line in the file of the flow it was part of.
	FlowLine int `json:"flow_line,omitempty"`

	App       string `json:"app,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Expect    string `json:"expect,omitempty"`
	Direction string `json:"direction,omitempty"`
	Path      string `json:"path,omitempty"`
	Label     string `json:"label,omitempty"`
	Timeout   string `json:"timeout,omitempty"`
	Last      string `json:"last,omitempty"`
	Filter    string `json:"filter,omitempty"`
	Frames    bool   `json:"frames,omitempty"`
	Trace     string `json:"trace,omitempty"`
	Setting   string `json:"setting,omitempty"`
	Value     string `json:"value,omitempty"`
	// Contains, Gone and HasValue are the options of a wait. HasValue is empty when the value isn't saved.
	Contains bool    `json:"contains,omitempty"`
	Gone     bool    `json:"gone,omitempty"`
	HasValue *string `json:"has_value,omitempty"`
	// Characters is the length of the text given to type. It is left out for a field that is or
	// could be a password.
	Characters *int `json:"characters,omitempty"`

	// Element is what the ref stood for. Keyboard replaces it, the ref and the point for a key of the
	// software keyboard, because they say which key it was.
	Element  *Element `json:"element,omitempty"`
	Keyboard bool     `json:"keyboard,omitempty"`
	Sent     bool     `json:"sent,omitempty"`
	// Points are where the action touched: one for a tap, two for a gesture.
	Points [][2]int `json:"points,omitempty"`

	// Taps are the targets of a run of taps, and Gap what was asked for. Taps is left out when a target
	// was a key of the software keyboard, which sets Keyboard, or wasn't on the screen: such a word
	// could be part of a text.
	Taps      []Tap            `json:"taps,omitempty"`
	Gap       string           `json:"gap,omitempty"`
	TapResult *protocol.TapRun `json:"tap_result,omitempty"`

	// Printed, Before and After are screen numbers, 0 for none.
	Printed int `json:"printed,omitempty"`
	Before  int `json:"before,omitempty"`
	After   int `json:"after,omitempty"`
	// Changes is set when only the changes were to be printed, and Moved when elements had moved.
	Changes bool `json:"changes,omitempty"`
	Moved   bool `json:"moved,omitempty"`

	Note string `json:"note,omitempty"`
	Text string `json:"text,omitempty"`
	// Size is how many bytes of logs, or how many React components, were returned.
	Size        *int             `json:"size,omitempty"`
	FrameTimes  *protocol.Frames `json:"frame_times,omitempty"`
	TraceResult *protocol.Trace  `json:"trace_result,omitempty"`
	// Code is empty for a step that worked. Message is left out where it could repeat something
	// that isn't saved.
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// Tap is one target of a run of taps. Target is the word as it was given, or as a ref if its label isn't
// saved. The point is 0,0 when nothing was sent.
type Tap struct {
	Target  string  `json:"target"`
	Element Element `json:"element"`
	X       int     `json:"x,omitempty"`
	Y       int     `json:"y,omitempty"`
}

// Stopped says that nothing is saved from step Next on, and why.
type Stopped struct {
	Kind string    `json:"k"`
	Next int       `json:"next"`
	Why  string    `json:"why"`
	Time time.Time `json:"time"`
}

// End says how the session ended and how many calls it had, saved or not.
type End struct {
	Kind  string    `json:"k"`
	How   string    `json:"how"`
	Steps int       `json:"steps"`
	Time  time.Time `json:"time"`
}
