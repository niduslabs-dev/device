package android

import (
	"errors"
	"os"
	"syscall"
)

// flock is the device lock as internal/session takes it on macOS.
func flock(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errBusy
	}
	return err
}
