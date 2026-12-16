package session

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var ErrBusy = errors.New("device busy")

// paths returns the socket and lock file of a normalized device.
func paths(device string) (sock, lockpath string, err error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	dir = filepath.Join(dir, "nidus-device")
	digest := sha256.Sum256([]byte(device))
	name := fmt.Sprintf("%x", digest[:16])
	return filepath.Join(dir, name+".sock"), filepath.Join(dir, name+".lock"), nil
}

// flock takes the lock without waiting. Child processes given the file keep the lock until they exit.
func flock(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	return err
}
