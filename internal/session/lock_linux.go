package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Open file description locks, the same numbers on amd64 and arm64. The syscall package doesn't
// name them.
const (
	fOFDGetLk = 36
	fOFDSetLk = 37
)

// stateBase is $XDG_STATE_HOME, or ~/.local/state.
func stateBase() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state"), nil
}

// flock takes the lock without waiting. Child processes given the file keep the lock until they exit.
//
// It is an open file description lock: owned and inherited like a flock, and unlike a flock on
// Linux it can be queried without being taken. The two kinds don't see each other.
func flock(file *os.File) error {
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	err := syscall.FcntlFlock(file.Fd(), fOFDSetLk, &lock)
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return ErrBusy
	}
	return err
}

// lockHeld reports whether any process holds the lock. It acquires nothing, so it cannot make a
// concurrent flock fail.
func lockHeld(lockpath string) (bool, error) {
	file, err := os.Open(lockpath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	if err := syscall.FcntlFlock(file.Fd(), fOFDGetLk, &lock); err != nil {
		return false, fmt.Errorf("check device lock: %w", err)
	}
	return lock.Type != syscall.F_UNLCK, nil
}
