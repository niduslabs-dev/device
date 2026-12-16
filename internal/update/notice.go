package update

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	checkEvery   = 24 * time.Hour
	checkTimeout = 2500 * time.Millisecond
)

type lastCheck struct {
	At     time.Time `json:"at"`
	Latest string    `json:"latest,omitempty"`
}

// Notice returns a line saying a newer release exists, or nothing. It asks the server at most
// once a day, remembers the answer in the file at cache, and says nothing about failures.
func Notice(ctx context.Context, base, current, cache string, now time.Time) string {
	if !versionPattern.MatchString(current) {
		return ""
	}
	var last lastCheck
	if data, err := os.ReadFile(cache); err == nil {
		_ = json.Unmarshal(data, &last)
	}
	if age := now.Sub(last.At); age >= checkEvery || age < 0 {
		// The attempt is recorded before it is made, so a slow or offline network costs one wait a day.
		last.At = now
		if save(cache, last) != nil {
			return ""
		}
		ctx, cancel := context.WithTimeout(ctx, checkTimeout)
		latest, err := Latest(ctx, base)
		cancel()
		if err == nil {
			last.Latest = latest
			_ = save(cache, last)
		}
	}
	if !Newer(last.Latest, current) {
		return ""
	}
	return fmt.Sprintf("device %s is available. Run: device update", last.Latest)
}

func save(path string, value lastCheck) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
