package session

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func stateBase() (string, error) { return os.UserConfigDir() }

// flock takes the lock without waiting. Child processes given the file keep the lock until they exit.
func flock(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	return err
}

// lockHeld reports whether any process holds the lock. It queries with F_GETLK, which on macOS
// sees flock locks and acquires nothing, so it cannot make a concurrent flock fail.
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
	if err := syscall.FcntlFlock(file.Fd(), syscall.F_GETLK, &lock); err != nil {
		return false, fmt.Errorf("check device lock: %w", err)
	}
	return lock.Type != syscall.F_UNLCK, nil
}
