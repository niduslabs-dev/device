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

// stateDir holds locks, sockets, owner records and sessions. Only the user can read it.
func stateDir() (string, error) {
	dir := os.Getenv("NIDUS_DEVICE_STATE_DIR")
	if dir == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(config, "nidus-device")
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
