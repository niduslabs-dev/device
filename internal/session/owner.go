package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// Status is who holds a device. It never contains a session id or token.
type Status struct {
	Device   string    `json:"device"`
	Owner    string    `json:"owner,omitempty"`
	Op       string    `json:"op"`
	Busy     bool      `json:"busy"`
	Reserved bool      `json:"reserved"`
	Since    time.Time `json:"since,omitzero"`
	Acted    time.Time `json:"acted,omitzero"`
	// Keep is how long the session may go without a call, such as 30m, if it asked for more than
	// the default.
	Keep string `json:"keep,omitempty"`
	// KeepWaited is that time while someone waits for the device, such as 2m. Runners before 0.19.0
	// leave it out: they don't end sooner for a waiter.
	KeepWaited string `json:"keepWaited,omitempty"`
	// Waiting names who waits for the device with --wait, first in line first. The command fills it
	// in, not the runner.
	Waiting []string `json:"waiting,omitempty"`
}

const (
	opStarting  = "starting"
	opReady     = "ready"
	opReleasing = "releasing"
	// opParking is a session ending with its runner kept, and opWarm a runner that is kept for the
	// next session. A warm device is not reserved.
	opParking     = "parking"
	opWarm        = "warm"
	opUnavailable = "unavailable"
	opUnreserved  = "unreserved"
)

func (s Status) holder() string {
	if s.Owner != "" {
		return fmt.Sprintf("%q", s.Owner)
	}
	return "another session"
}

// Describe says in one line who holds the device and who waits for it.
func (s Status) Describe(now time.Time) string {
	if len(s.Waiting) == 0 {
		return s.describeHolder(now)
	}
	if !s.Reserved {
		return fmt.Sprintf("%s is free, next in line: %s", s.Device, quoted(s.Waiting))
	}
	line := s.describeHolder(now) + ". Waiting: " + quoted(s.Waiting)
	if s.KeepWaited != "" && !s.starting() && !s.ending() {
		line += ", who get it after " + s.KeepWaited + " with no calls"
	}
	return line
}

func (s Status) starting() bool { return s.Op == opStarting }

func (s Status) ending() bool {
	return s.Op == opReleasing || s.Op == opParking || s.Op == opUnavailable
}

func (s Status) describeHolder(now time.Time) string {
	line := fmt.Sprintf("%s is taken by %s", s.Device, s.holder())
	if !s.Since.IsZero() {
		line += " for " + Span(now.Sub(s.Since))
	}
	switch {
	case s.ending():
		return line + ", cleaning up"
	case s.starting():
		line += ", starting now"
	case s.Busy:
		line += ", acting now"
	case !s.Acted.IsZero():
		line += ", last acted " + Span(now.Sub(s.Acted)) + " ago"
	}
	if s.Keep != "" {
		line += ", kept for up to " + s.Keep + " with no calls"
	}
	return line
}

// Span is a length of time in words, such as 45s or 1h 5m.
func Span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(max(d, 0).Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

func ownerPath(lockpath string) string { return lockpath + ".owner" }

func writeOwner(path string, view Status) error {
	data, err := json.Marshal(view)
	if err != nil {
		return err
	}
	return writeFileAtomically(path, data)
}

func readOwner(lockpath string) (Status, error) {
	var view Status
	data, err := os.ReadFile(ownerPath(lockpath))
	if err != nil {
		return view, err
	}
	return view, json.Unmarshal(data, &view)
}

// closeReservation closes the backend and removes the owner record. A failed close keeps the record.
func closeReservation(b protocol.Backend, ownerRecord string) error {
	if err := b.Close(); err != nil {
		return err
	}
	if err := os.Remove(ownerRecord); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// statusWithoutSocket describes a device whose runner is not answering. The owner record counts
// only while the lock is held, because a killed runner leaves its record behind.
func statusWithoutSocket(device, lockpath string) (Status, error) {
	held, err := lockHeld(lockpath)
	if err != nil || !held {
		return Status{Device: device, Op: opUnreserved}, err
	}
	view := Status{Device: device, Op: opUnavailable, Reserved: true}
	data, err := os.ReadFile(ownerPath(lockpath))
	if errors.Is(err, os.ErrNotExist) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	if err := json.Unmarshal(data, &view); err != nil {
		return Status{}, err
	}
	if view.Op == opReady || view.Op == opParking || view.Op == opWarm {
		view.Op = opUnavailable
	}
	view.Reserved, view.Busy = true, false
	return view, nil
}
