package trail

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	// queued is how many steps may wait for a slow disk before more are dropped.
	queued = 64
	// closeWait is the longest that the end of a session waits for the last steps to be saved.
	closeWait = 500 * time.Millisecond

	lastNumberFile = "last"
	numberTries    = 100
)

// Call is one finished call, as the runner knows it.
type Call struct {
	Request  protocol.Request
	Response protocol.Response
	Observed protocol.Observed
	Started  time.Time
	Took     time.Duration
	// FlowLine is the step's line in the file of the flow it was part of, or 0.
	FlowLine int

	number int
}

// Writer saves the steps of one session. Its own goroutine does all the work, so a call never waits
// for the disk, and nothing that goes wrong reaches the caller. A nil Writer saves nothing.
type Writer struct {
	dir     string
	session Session
	target  Target
	calls   chan Call
	closing sync.Once
	ending  chan End
	done    chan struct{}
	steps   int
	missed  atomic.Int64
	// log gets the first reason that something wasn't saved.
	log    io.Writer
	logged bool

	// The rest belongs to the goroutine.
	file    *os.File
	size    int64
	broken  bool
	stopped bool
	filter  *filter
	screens map[[sha256.Size]byte]int
	number  int
	// limit and write are replaced in tests.
	limit int64
	write func(*os.File, []byte) (int, error)
}

// Start begins a session's trail. Of session only the device, owner and version are used. If saving
// fails, the reason goes to log once.
func Start(dir string, session Session, target Target, log io.Writer) *Writer {
	w := newWriter(dir, session, target, log)
	go w.run()
	return w
}

func newWriter(dir string, session Session, target Target, log io.Writer) *Writer {
	session.Kind, session.Format, session.Started = kindSession, formatVersion, time.Now().Round(0)
	return &Writer{
		dir: dir, session: session, target: target, log: log, calls: make(chan Call, queued), ending: make(chan End, 1),
		done: make(chan struct{}), filter: newFilter(), screens: map[[sha256.Size]byte]int{}, limit: MaxSession,
		write: func(file *os.File, data []byte) (int, error) { return file.Write(data) },
	}
}

// Add saves a call. Calls to it must be serialized, also with Close.
func (w *Writer) Add(call Call) {
	if w == nil {
		return
	}
	w.steps++
	call.number = w.steps
	select {
	case w.calls <- call:
	default:
		w.missed.Add(1)
	}
}

// Close saves how the session ended. It gives up on a disk that doesn't answer.
func (w *Writer) Close(how string) {
	if w == nil {
		return
	}
	w.closing.Do(func() {
		w.ending <- End{Kind: kindEnd, How: how, Steps: w.steps, Time: time.Now().Round(0)}
		close(w.calls)
	})
	select {
	case <-w.done:
	case <-time.After(closeWait):
	}
}

func (w *Writer) run() {
	defer close(w.done)
	w.opened()
	for call := range w.calls {
		w.save(call)
	}
	if w.missed.Load() > 0 {
		w.failed(errors.New("the disk was too slow"))
	}
	end := <-w.ending
	if w.opened() {
		w.append(end)
	}
	if w.file != nil {
		w.file.Close()
	}
}

func (w *Writer) failed(err error) {
	if !w.logged {
		w.logged = true
		fmt.Fprintf(w.log, "the trail is not complete: %v\n", err)
	}
}

// opened reports whether there is a file to write to. A file that couldn't be made is tried again
// at each step, because a full disk can get room.
func (w *Writer) opened() bool {
	if w.file != nil {
		return true
	}
	if !Enabled(w.dir, w.target) {
		w.stopped = true
		return false
	}
	file, number, err := create(w.dir)
	if err != nil {
		w.failed(err)
		return false
	}
	w.file, w.session.Number = file, number
	if err := w.append(w.session); err != nil {
		// Without its first line the file says nothing.
		os.Remove(file.Name())
		file.Close()
		w.file, w.size, w.broken = nil, 0, false
		return false
	}
	return true
}

// create makes the next session's file and locks it. The lock says that the session is running.
func create(dir string) (*os.File, int, error) {
	if err := makeDir(dir); err != nil {
		return nil, 0, err
	}
	number := 0
	if data, err := os.ReadFile(filepath.Join(dir, lastNumberFile)); err == nil {
		number, _ = strconv.Atoi(strings.TrimSpace(string(data)))
	}
	existing, err := numbers(dir)
	if err != nil {
		return nil, 0, err
	}
	if len(existing) > 0 {
		number = max(number, existing[len(existing)-1])
	}
	for range numberTries {
		number++
		file, err := os.OpenFile(filePath(dir, number), os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
			file.Close()
			return nil, 0, err
		}
		// Only for the numbers: after a clean-up the highest file may be gone.
		replaceFile(filepath.Join(dir, lastNumberFile), []byte(strconv.Itoa(number)))
		return file, number, nil
	}
	return nil, 0, errors.New("no free number for a new file")
}

func filePath(dir string, number int) string {
	return filepath.Join(dir, strconv.Itoa(number)+extension)
}

// numbers lists the saved sessions, oldest first.
func numbers(dir string) ([]int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var found []int
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), extension)
		if number, err := strconv.Atoi(name); ok && err == nil && number > 0 {
			found = append(found, number)
		}
	}
	slices.Sort(found)
	return found, nil
}

func (w *Writer) save(call Call) {
	if w.stopped {
		return
	}
	if w.file != nil && !Enabled(w.dir, w.target) {
		w.stop(StoppedOff, call.number)
		return
	}
	if !w.opened() {
		w.missed.Add(1)
		return
	}
	step, printed, before, after := w.filter.step(call)
	var lines bytes.Buffer
	added := map[[sha256.Size]byte]int{}
	number := func(screen *Screen) int {
		if screen == nil {
			return 0
		}
		return w.screenNumber(screen, &lines, added)
	}
	step.Printed = number(printed)
	if before != nil && printed != nil && sameScreen(*before, *printed) {
		step.Before = step.Printed
	} else {
		step.Before = number(before)
	}
	step.After = number(after)
	line, err := json.Marshal(step)
	if err != nil {
		w.failed(err)
		w.missed.Add(1)
		return
	}
	lines.Write(append(line, '\n'))
	if w.size+int64(lines.Len()) > w.limit {
		w.stop(StoppedFull, call.number)
		return
	}
	if err := w.put(lines.Bytes()); err != nil {
		w.missed.Add(1)
		return
	}
	for hash, number := range added {
		w.screens[hash] = number
	}
}

func (w *Writer) stop(why string, next int) {
	w.stopped = true
	w.append(Stopped{Kind: kindStopped, Next: next, Why: why, Time: time.Now().Round(0)})
}

// screenNumber returns a screen's number, adding the screen to lines if it isn't in the file yet.
func (w *Writer) screenNumber(screen *Screen, lines *bytes.Buffer, added map[[sha256.Size]byte]int) int {
	data, err := json.Marshal(screen)
	if err != nil {
		return 0
	}
	hash := sha256.Sum256(data)
	if number, ok := w.screens[hash]; ok {
		return number
	}
	if number, ok := added[hash]; ok {
		return number
	}
	w.number++
	numbered := *screen
	numbered.Number = w.number
	if data, err = json.Marshal(numbered); err != nil {
		return 0
	}
	lines.Write(append(data, '\n'))
	added[hash] = w.number
	return w.number
}

// sameScreen compares screens without refs and details, which a screen that wasn't printed lacks.
func sameScreen(a, b Screen) bool {
	return a.App == b.App && a.Window == b.Window && a.Keyboard == b.Keyboard &&
		slices.EqualFunc(a.Elements, b.Elements, func(x, y Element) bool {
			x.Ref, x.Detail, y.Ref, y.Detail = "", "", "", ""
			return x == y
		})
}

func (w *Writer) append(line any) error {
	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	return w.put(append(data, '\n'))
}

// put adds whole lines in one write. What a failed write left behind is cut off, or else ended with
// a line break before the next one, so it can't spoil a later line.
func (w *Writer) put(data []byte) error {
	if w.broken {
		data = append([]byte{'\n'}, data...)
	}
	written, err := w.write(w.file, data)
	w.size += int64(written)
	if err != nil {
		w.failed(err)
		if written > 0 {
			if w.file.Truncate(w.size-int64(written)) == nil {
				w.size -= int64(written)
			} else {
				w.broken = true
			}
		}
		return err
	}
	w.broken = false
	return nil
}
