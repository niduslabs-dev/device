package android

import (
	"errors"
	"os"
	"syscall"
)

// flock is the device lock as internal/session takes it on Linux, an open file description lock.
func flock(file *os.File) error {
	const setLock = 37
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	err := syscall.FcntlFlock(file.Fd(), setLock, &lock)
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return errBusy
	}
	return err
}
