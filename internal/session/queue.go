package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Callers of `use --wait` queue with a ticket each: a numbered file beside the device's lock, which
// its waiter holds locked. A ticket counts only while it is locked, so a waiter that dies is out at
// once. The first in line reserves the device the way any `use` does, so the device's own lock still
// decides.
const (
	maxWait = time.Hour
	// staleTicket is how old an unlocked ticket has to be to be deleted. A new one is unlocked for
	// a moment.
	staleTicket = time.Minute

	ticketMark   = ".wait-"
	exitTimedOut = 3
	// exitSignal plus a signal's number is the exit status of a command that the signal stopped.
	exitSignal = 128
)

// Tests shorten these.
var (
	// waitPoll is how often a waiter looks at the device and the queue, and presencePoll how often
	// it checks that the device is still there.
	waitPoll     = time.Second
	presencePoll = 5 * time.Second
	// abandonWait is how long a stopped waiter gives a runner it had just started to end.
	abandonWait = 10 * time.Second
)

// What a stopped command says about the device.
const (
	nothingReserved = "Nothing was reserved."
	stillStarting   = "The device may stay reserved for a moment, and then frees itself."
)

// ticket is one waiter's place in a device's queue.
type ticket struct {
	Device string `json:"device"`
	Owner  string `json:"owner"`
	path   string
	file   *os.File
}

// ParseWait reads the value of --wait: how long to wait for the device.
func ParseWait(value string) (time.Duration, error) {
	wait, err := time.ParseDuration(value)
	if err != nil {
		return 0, errWait()
	}
	return wait, checkWait(wait)
}

func checkWait(wait time.Duration) error {
	if wait <= 0 || wait > maxWait {
		return errWait()
	}
	return nil
}

func errWait() error {
	return &Error{Code: "usage", Message: fmt.Sprintf("--wait takes a duration over 0 and up to %s, such as 10m.", limitText(maxWait))}
}

// StopSignals returns a context that SIGINT or SIGTERM ends, with an *Error as its cause.
// They stay caught until the process exits: one that comes after the id is printed must not turn a
// delivered session into a failed command.
func StopSignals() context.Context {
	ctx, cancel := context.WithCancelCause(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		name, number := "SIGINT", syscall.SIGINT
		if received := <-signals; received == syscall.SIGTERM {
			name, number = "SIGTERM", syscall.SIGTERM
		}
		cancel(&Error{Code: "interrupted", Message: "Stopped by " + name + ".", Exit: exitSignal + int(number)})
	}()
	return ctx
}

// stoppedError is why ctx ended, followed by what that means for the device.
func stoppedError(ctx context.Context, outcome string) error {
	err := context.Cause(ctx)
	var coded *Error
	if !errors.As(err, &coded) {
		return err
	}
	stopped := *coded
	stopped.Message += " " + outcome
	return &stopped
}

// Deliver hands a new session's id to the caller with write. If that fails, or ctx ends before it
// is done, nobody can be relied on to know the id, so the session is ended.
func Deliver(ctx context.Context, id string, write func() error) error {
	// Without this, a closed stdout would kill the process before it could end the session.
	signal.Ignore(syscall.SIGPIPE)
	if ctx.Err() == nil {
		if err := write(); err != nil {
			_, outcome := giveUp(id)
			return &Error{Code: "not_delivered", Message: fmt.Sprintf("The session id could not be printed: %v. %s", err, outcome)}
		}
	}
	if ctx.Err() != nil {
		_, outcome := giveUp(id)
		return stoppedError(ctx, outcome)
	}
	return nil
}

// giveUp ends a session that nobody will use. It reports whether the device is free, and what to
// say about it.
func giveUp(id string) (freed bool, outcome string) {
	_, err := Done(id)
	switch codeOf(err) {
	case "":
		if err == nil {
			return true, nothingReserved
		}
	case "not_restored":
		return true, err.Error()
	}
	return false, stillStarting
}

// UseWhenFree is Use for a caller that waits up to wait for its turn. The limit is on the waiting:
// a start that has begun is finished. notify gets a line whenever the holder or the place changes.
func UseWhenFree(ctx context.Context, target, owner string, keep, wait time.Duration, notify func(string)) (id, device string, err error) {
	if err := errors.Join(checkUse(owner, keep), checkWait(wait)); err != nil {
		return "", "", err
	}
	if device, err = resolveTarget(ctx, target); err == nil {
		err = checkPresent(ctx, device)
	}
	if ctx.Err() != nil {
		return "", "", stoppedError(ctx, nothingReserved)
	}
	if err != nil {
		return "", "", err
	}
	sock, lockpath, err := paths(device)
	if err != nil {
		return "", "", err
	}
	own, err := joinQueue(device, owner, lockpath)
	if err != nil {
		return "", "", err
	}
	defer own.leave()

	deadline := time.Now().Add(wait)
	checked, told := time.Now(), ""
	for {
		view, err := statusOf(device, sock, lockpath)
		if err != nil {
			return "", "", err
		}
		queue, err := liveTickets(lockpath)
		if err != nil {
			return "", "", err
		}
		place := slices.IndexFunc(queue, func(t ticket) bool { return t.path == own.path })
		if place < 0 {
			return "", "", &Error{Code: "queue_lost", Message: fmt.Sprintf("Lost the place in line for %s, because its file is gone or unreadable. %s Run the command again to wait at the back.", device, nothingReserved)}
		}
		ahead := queue[:place]
		if !view.Reserved && len(ahead) == 0 {
			id, _, err := start(ctx, device, owner, keep)
			if err == nil || codeOf(err) != "busy" {
				return id, device, err
			}
			// Someone who doesn't know the queue was faster. The place in it stays.
			if view, err = statusOf(device, sock, lockpath); err != nil {
				return "", "", err
			}
		}
		// Between two sessions the device is free for a moment, which is not worth a line.
		if line := waitingLine(view, ahead); line != told && (view.Reserved || told == "" && len(ahead) > 0) {
			notify(line)
			told = line
		}
		left := time.Until(deadline)
		if left <= 0 {
			return "", "", &Error{Code: "wait_timeout", Exit: exitTimedOut, Message: fmt.Sprintf("%s did not come free within %s. %s\n%s", device, limitText(wait), nothingReserved, withQueue(view, ahead).Describe(time.Now()))}
		}
		select {
		case <-ctx.Done():
			return "", "", stoppedError(ctx, nothingReserved)
		case <-time.After(min(waitPoll, left)):
		}
		if time.Since(checked) >= presencePoll {
			bounded, cancel := context.WithDeadline(ctx, deadline)
			err := checkPresent(bounded, device)
			cancel()
			// Only an answer without the device counts, not a listing that failed.
			var gone *Error
			if errors.As(err, &gone) {
				return "", "", &Error{Code: gone.Code, Message: "Stopped waiting. " + nothingReserved + " " + gone.Message}
			}
			checked = time.Now()
		}
	}
}

func codeOf(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// joinQueue takes the place behind every ticket there is.
func joinQueue(device, owner, lockpath string) (*ticket, error) {
	paths, err := filepath.Glob(lockpath + ticketMark + "*")
	if err != nil {
		return nil, err
	}
	last := 0
	for _, path := range paths {
		number, _, _ := strings.Cut(strings.TrimPrefix(path, lockpath+ticketMark), "-")
		if value, err := strconv.Atoi(number); err == nil {
			last = max(last, value)
		}
		info, err := os.Stat(path)
		if err != nil || time.Since(info.ModTime()) < staleTicket {
			continue
		}
		if held, err := lockHeld(path); err == nil && !held {
			os.Remove(path)
		}
	}
	unique, err := newID()
	if err != nil {
		return nil, err
	}
	own := &ticket{Device: device, Owner: owner, path: fmt.Sprintf("%s%s%08d-%s", lockpath, ticketMark, last+1, unique)}
	data, err := json.Marshal(own)
	if err != nil {
		return nil, err
	}
	if own.file, err = os.OpenFile(own.path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600); err != nil {
		return nil, err
	}
	// Written before it is locked, so a ticket that counts is complete.
	_, err = own.file.Write(data)
	if err := errors.Join(err, flock(own.file)); err != nil {
		own.leave()
		return nil, err
	}
	return own, nil
}

func (t *ticket) leave() {
	os.Remove(t.path)
	t.file.Close()
}

// liveTickets returns the waiters of the device with this lock path, or of every device when it is
// a pattern, first in line first. It takes no lock and deletes nothing.
func liveTickets(lockpath string) ([]ticket, error) {
	paths, err := filepath.Glob(lockpath + ticketMark + "*")
	if err != nil {
		return nil, err
	}
	var live []ticket
	for _, path := range paths {
		held, err := lockHeld(path)
		if err != nil {
			return nil, err
		}
		waiting := ticket{path: path}
		data, err := os.ReadFile(path)
		if held && err == nil && json.Unmarshal(data, &waiting) == nil {
			live = append(live, waiting)
		}
	}
	return live, nil
}

// withQueue adds the waiters to a device's status. The first one keeps its ticket until its session
// has started, and is left out while it is the one starting.
func withQueue(view Status, queue []ticket) Status {
	for index, waiting := range queue {
		if index == 0 && view.Op == opStarting && view.Owner == waiting.Owner {
			continue
		}
		view.Waiting = append(view.Waiting, waiting.Owner)
	}
	return view
}

// waitingLine says who holds the device and who is ahead, without times, so it changes only when
// one of them does.
func waitingLine(view Status, ahead []ticket) string {
	holder := "free"
	if view.Reserved {
		holder = "taken by " + view.holder()
	}
	place := "You are next."
	if names := withQueue(view, ahead).Waiting; len(names) > 0 {
		place = fmt.Sprintf("You are number %d in line, behind %s.", len(names)+1, quoted(names))
	}
	return fmt.Sprintf("Waiting for %s, %s. %s", view.Device, holder, place)
}

func quoted(names []string) string {
	list := make([]string, len(names))
	for index, name := range names {
		list[index] = strconv.Quote(name)
	}
	return strings.Join(list, ", ")
}

// errQueued refuses a `use` without --wait while others wait, or returns nil if nobody does.
func errQueued(device string) error {
	sock, lockpath, err := paths(device)
	if err != nil {
		return err
	}
	queue, err := liveTickets(lockpath)
	if err != nil || len(queue) == 0 {
		return err
	}
	view, err := statusOf(device, sock, lockpath)
	if err != nil {
		return err
	}
	return &Error{Code: "busy", Message: withQueue(view, queue).Describe(time.Now()) + "\nTo wait for your turn, add --wait 10m."}
}
