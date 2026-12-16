package session

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var ErrBusy = errors.New("device busy")

// stateDir holds locks, sockets, owner records and sessions. Only the user can read it.
func stateDir() (string, error) {
	dir := os.Getenv("NIDUS_DEVICE_STATE_DIR")
	if dir == "" {
		base, err := stateBase()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "nidus-device")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, os.Chmod(dir, 0700)
}

// paths returns the socket and lock file of a normalized device.
func paths(device string) (sock, lockpath string, err error) {
	dir, err := stateDir()
	if err != nil {
		return "", "", err
	}
	digest := sha256.Sum256([]byte(device))
	name := fmt.Sprintf("%x", digest[:16])
	return filepath.Join(dir, name+".sock"), filepath.Join(dir, name+".lock"), nil
}
