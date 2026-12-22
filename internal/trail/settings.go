package trail

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

const settingsFile = "settings.json"

// settings is what `device trail on|off` remembers. A phone is off unless it is in Phones, which
// has hardware serial numbers.
type settings struct {
	Off    bool     `json:"off,omitempty"`
	Phones []string `json:"phones,omitempty"`
}

// Target is a device as the settings know it. Serial is a phone's hardware serial number, which is
// the same over USB and Wi-Fi, or empty if it couldn't be read.
type Target struct {
	Phone  bool   `json:"phone,omitempty"`
	Serial string `json:"serial,omitempty"`
}

func readSettings(dir string) (settings, error) {
	data, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if errors.Is(err, os.ErrNotExist) {
		return settings{}, nil
	}
	var kept settings
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	return kept, err
}

// Enabled reports whether a target's sessions are saved. Settings that can't be read count as off.
func Enabled(dir string, target Target) bool {
	kept, err := readSettings(dir)
	return err == nil && !kept.Off && (!target.Phone || target.Serial != "" && slices.Contains(kept.Phones, target.Serial))
}

// AnyPhone reports whether some phone is on, so that a serial number is only looked up when it matters.
func AnyPhone(dir string) bool {
	kept, err := readSettings(dir)
	return err == nil && !kept.Off && len(kept.Phones) > 0
}

// Off reports whether the trail is off for every device.
func Off(dir string) bool {
	kept, err := readSettings(dir)
	return err != nil || kept.Off
}

// Switch turns the trail on or off, for every device or for the phone with this hardware serial.
func Switch(dir, serial string, on bool) error {
	if err := makeDir(dir); err != nil {
		return err
	}
	// Unreadable settings count as off, and only turning the trail on or off replaces them.
	kept, err := readSettings(dir)
	if err != nil {
		kept = settings{Off: true}
	}
	if serial == "" {
		kept.Off = !on
	} else {
		kept.Phones = slices.DeleteFunc(kept.Phones, func(other string) bool { return other == serial })
		if on {
			kept.Phones = append(kept.Phones, serial)
		}
	}
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(dir, settingsFile), data)
}

func makeDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.Chmod(dir, 0700)
}

// replaceFile writes a file in one move, readable only by the user.
func replaceFile(path string, data []byte) error {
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
