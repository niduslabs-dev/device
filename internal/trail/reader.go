package trail

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

const (
	// EndedRunning is a session that is still going, and EndedStopped one whose runner was gone
	// before it could say how it ended. The other ways are the runner's own words.
	EndedRunning = "running"
	EndedStopped = "stopped"
)

// ErrNone says that there is no saved session with a number.
var ErrNone = errors.New("no such session")

// Summary is one saved session in a list.
type Summary struct {
	Number  int       `json:"number"`
	Device  string    `json:"device"`
	Owner   string    `json:"owner"`
	Version string    `json:"version,omitempty"`
	Started time.Time `json:"started"`
	Seconds int64     `json:"seconds"`
	// Steps is how many calls the session had, as far as the file knows, and Missing how many of
	// them couldn't be saved.
	Steps   int    `json:"steps"`
	Missing int    `json:"missing,omitempty"`
	Ended   string `json:"ended"`
	// Stopped is why nothing more was saved from step StoppedAt on: full or off.
	Stopped   string `json:"stopped,omitempty"`
	StoppedAt int    `json:"stopped_at,omitempty"`
}

// Record is one whole saved session.
type Record struct {
	Summary
	Saved   []Step         `json:"saved"`
	Screens map[int]Screen `json:"-"`
}

// Sessions lists the saved sessions, newest first.
func Sessions(dir string) ([]Summary, error) {
	found, err := numbers(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Summary
	for index := len(found) - 1; index >= 0; index-- {
		// A file can be cleaned up while the list is read, and one that has just been made is empty.
		if record, err := read(dir, found[index], false); err == nil {
			list = append(list, record.Summary)
		}
	}
	return list, nil
}

// Open reads one saved session.
func Open(dir string, number int) (Record, error) { return read(dir, number, true) }

func read(dir string, number int, whole bool) (Record, error) {
	file, err := os.Open(filePath(dir, number))
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, ErrNone
	}
	if err != nil {
		return Record{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Record{}, err
	}
	running := locked(file)
	record := Record{Screens: map[int]Screen{}}
	var end *End
	last, saved, started := info.ModTime(), 0, false
	reader := bufio.NewReaderSize(file, 1<<16)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			// What follows the last line break was cut short.
			break
		}
		if err != nil {
			return Record{}, err
		}
		var kind string
		if rest, ok := bytes.CutPrefix(line, []byte(`{"k":"`)); ok {
			name, _, _ := bytes.Cut(rest, []byte{'"'})
			kind = string(name)
		}
		switch kind {
		case kindSession:
			var session Session
			if json.Unmarshal(line, &session) == nil {
				started = true
				record.Number, record.Device, record.Owner, record.Version = number, session.Device, session.Owner, session.Version
				record.Started = session.Started
			}
		case kindScreen:
			var screen Screen
			if whole && json.Unmarshal(line, &screen) == nil {
				record.Screens[screen.Number] = screen
			}
		case kindStep:
			var step Step
			if json.Unmarshal(line, &step) == nil {
				saved++
				record.Steps = max(record.Steps, step.Number)
				if whole {
					record.Saved = append(record.Saved, step)
				}
			}
		case kindStopped:
			var stopped Stopped
			if json.Unmarshal(line, &stopped) == nil {
				record.Stopped, record.StoppedAt = stopped.Why, stopped.Next
			}
		case kindEnd:
			var ended End
			if json.Unmarshal(line, &ended) == nil {
				end = &ended
			}
		}
	}
	if !started {
		return Record{}, fmt.Errorf("session %d has an unreadable file", number)
	}
	known := record.Steps
	switch {
	case end != nil:
		record.Ended, record.Steps, last, known = end.How, end.Steps, end.Time, end.Steps
	case running:
		record.Ended, last = EndedRunning, time.Now()
	default:
		record.Ended = EndedStopped
	}
	if record.StoppedAt > 0 {
		known = record.StoppedAt - 1
		record.Steps = max(record.Steps, known)
	}
	record.Missing = max(known-saved, 0)
	record.Seconds = int64(max(last.Sub(record.Started), 0).Seconds())
	return record, nil
}

// locked reports whether a runner is still writing the file.
func locked(file *os.File) bool {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return false
}

// Clean deletes the files of sessions that ended more than Life ago, and then the oldest until the
// rest fit in MaxTotal. A running session's file always stays.
func Clean(dir string, now time.Time) { clean(dir, now, MaxTotal) }

func clean(dir string, now time.Time, most int64) {
	found, err := numbers(dir)
	if err != nil {
		return
	}
	total := int64(0)
	sizes := map[int]int64{}
	for _, number := range found {
		info, err := os.Stat(filePath(dir, number))
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > Life && remove(dir, number) {
			continue
		}
		sizes[number] = info.Size()
		total += info.Size()
	}
	for _, number := range found {
		if total <= most {
			return
		}
		if size, ok := sizes[number]; ok && remove(dir, number) {
			total -= size
		}
	}
}

func remove(dir string, number int) bool {
	file, err := os.Open(filePath(dir, number))
	if err != nil {
		return false
	}
	defer file.Close()
	if locked(file) {
		return false
	}
	return os.Remove(file.Name()) == nil
}
