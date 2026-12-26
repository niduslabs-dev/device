package session

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"niduslabs.dev/device/internal/version"
)

const (
	idAlphabet      = "abcdefghjkmnpqrstvwxyz23456789"
	idLength        = 8
	sessionsDirName = "sessions"
	endedRecordLife = 7 * 24 * time.Hour
)

var idPattern = regexp.MustCompile(`^[a-hj-kmnp-tv-z2-9]{8}$`)

// Ways a session ends.
const (
	endedDone    = "done"
	endedExpired = "expired"
	endedStopped = "stopped"
	// endedFreed is an expiry because someone waited for the device.
	endedFreed = "freed"
)

// record is what a session id stands for. It is stored in a file only the user can read.
type record struct {
	Device string `json:"device"`
	Token  string `json:"token,omitempty"`
	Ended  string `json:"ended,omitempty"`
	// Problem is what the person has to know about how the session started or ended, such as a
	// setting that could not be put back.
	Problem string `json:"problem,omitempty"`
	// Version is the version of the runner, which stays the same when device is updated mid-session.
	Version string `json:"version,omitempty"`
	// Idle is how long the session could go without a call. Runners before 0.11.0 leave it out.
	Idle time.Duration `json:"idle,omitempty"`
	// KeepWaited is how long the session may go without a call while someone waits for the device.
	// Runners before 0.19.0 leave it out. In an ended session it is set only if that ended it.
	KeepWaited time.Duration `json:"keepWaited,omitempty"`
	// Trail is set while a phone's session is saved, which the person is told.
	Trail bool `json:"trail,omitempty"`
}

// IsID reports whether s has the shape of a session id.
func IsID(s string) bool { return idPattern.MatchString(s) }

func newID() (string, error) {
	id := make([]byte, idLength)
	for index := range id {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(idAlphabet))))
		if err != nil {
			return "", err
		}
		id[index] = idAlphabet[n.Int64()]
	}
	return string(id), nil
}

func recordPath(id string) (string, error) {
	if !IsID(id) {
		return "", errUnknown(id)
	}
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, sessionsDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, id+".json"), nil
}

func writeRecord(id string, value record) error {
	path, err := recordPath(id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeFileAtomically(path, data)
}

// writeEnded records how a session with these limits ended. One that was freed for a waiter counts as
// expired, which older versions know too, after the time that then applied.
func writeEnded(id, device, how, problem string, idle, waited time.Duration) error {
	ended := record{Device: device, Ended: how, Problem: problem, Idle: idle}
	if how == endedFreed {
		ended.Ended, ended.Idle, ended.KeepWaited = endedExpired, waited, waited
	}
	return writeRecord(id, ended)
}

func readRecord(id string) (record, error) {
	path, err := recordPath(id)
	if err != nil {
		return record{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return record{}, errUnknown(id)
	}
	if err != nil {
		return record{}, err
	}
	var value record
	if err := json.Unmarshal(data, &value); err != nil {
		return record{}, fmt.Errorf("session %s has an unreadable record", id)
	}
	return value, nil
}

// pruneRecords removes sessions that ended long ago.
func pruneRecords(now time.Time) {
	dir, err := stateDir()
	if err != nil {
		return
	}
	paths, err := filepath.Glob(filepath.Join(dir, sessionsDirName, "*.json"))
	if err != nil {
		return
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || now.Sub(info.ModTime()) < endedRecordLife {
			continue
		}
		var value record
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &value) == nil && value.Ended != "" {
			os.Remove(path)
		}
	}
}

// writeFileAtomically replaces path with data, readable only by the user.
func writeFileAtomically(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func errUnknown(id string) error {
	return &Error{Code: "unknown_session", Message: fmt.Sprintf("There is no session %q. Reserve a device with: device use ios|android --as <name>", id)}
}

func errEnded(id string, ended record) error {
	idle := ended.Idle
	if idle <= 0 {
		idle = idleTimeout()
	}
	err := endedMessage(id, ended.Ended, idle)
	if ended.Ended == endedExpired && ended.KeepWaited > 0 {
		err.Message = fmt.Sprintf("Session %s had no call for %s while someone was waiting for the device, so it was freed for them. Nothing was sent. To queue for it again: device use %s --as <name> --wait 10m", id, limitText(ended.KeepWaited), ended.Device)
	}
	if ended.Problem != "" {
		err.Message += "\n" + ended.Problem
	}
	return err
}

func endedMessage(id, how string, idle time.Duration) *Error {
	switch how {
	case endedExpired:
		return &Error{Code: "session_expired", Message: fmt.Sprintf("Session %s expired after %s with no calls. Nothing was sent. Reserve again with: device use ios|android --as <name>", id, limitText(idle))}
	case endedDone:
		return &Error{Code: "session_done", Message: fmt.Sprintf("Session %s was ended with done. Nothing was sent.", id)}
	default:
		return &Error{Code: "session_stopped", Message: fmt.Sprintf("Session %s ended because its runner stopped. Nothing was sent. Reserve again with: device use ios|android --as <name>", id)}
	}
}

func errOutdated(id, runner string) error {
	if runner == "" {
		runner = "an older version"
	}
	return &Error{Code: "session_outdated", Message: fmt.Sprintf("Session %s is still running device %s, which can't do this. Nothing was sent. To use device %s, run device %s done and reserve again.", id, runner, version.Version, id)}
}
