package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"niduslabs.dev/device/internal/protocol"
)

type statusView struct {
	Device   string `json:"device"`
	Owner    string `json:"owner"`
	Op       string `json:"op"`
	Busy     bool   `json:"busy"`
	Reserved bool   `json:"reserved"`
}

func ownerPath(lockpath string) string { return lockpath + ".owner" }

func writeOwner(path string, view statusView) error {
	data, err := json.Marshal(view)
	if err != nil {
		return err
	}
	return writeOwnerRecord(path, data)
}

// writeOwnerRecord replaces the record atomically.
func writeOwnerRecord(path string, data []byte) error {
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
func statusWithoutSocket(device, lockpath string) (statusView, error) {
	held, err := lockHeld(lockpath)
	if err != nil || !held {
		return statusView{Device: device, Op: "unreserved"}, err
	}
	view := statusView{Device: device, Op: "unavailable", Reserved: true}
	data, err := os.ReadFile(ownerPath(lockpath))
	if errors.Is(err, os.ErrNotExist) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	if err := json.Unmarshal(data, &view); err != nil {
		return statusView{}, err
	}
	if view.Op == "ready" {
		view.Op = "unavailable"
	}
	view.Busy = false
	return view, nil
}
