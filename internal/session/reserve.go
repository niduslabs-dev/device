package session

import (
	"context"
	"errors"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"niduslabs.dev/device/internal/android"
	"niduslabs.dev/device/internal/ios"
	"niduslabs.dev/device/internal/protocol"
)

// Serve reserves a device and answers calls for it until it is released or signalled.
func Serve(rawDevice, owner, token string) (err error) {
	device, err := normalizeDevice(rawDevice)
	if err != nil {
		return err
	}
	if token == "" || strings.TrimSpace(owner) == "" {
		return errors.New("--owner and NIDUS_DEVICE_TOKEN required")
	}

	sock, lockpath, err := paths(device)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(lockpath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := flock(lock); err != nil {
		return err
	}
	ownerRecord := ownerPath(lockpath)
	view := statusView{Device: device, Owner: owner, Op: "starting", Reserved: true}
	previousOwner, err := os.ReadFile(ownerRecord)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeOwner(ownerRecord, view); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var b protocol.Backend
	platform, id, _ := strings.Cut(device, ":")
	if platform == "ios" {
		b, err = ios.New(id, lock)
	} else {
		b, err = android.New(id, lock)
	}
	if err != nil {
		if previousOwner != nil {
			return errors.Join(err, writeOwnerRecord(ownerRecord, previousOwner))
		}
		view.Op = "unavailable"
		return errors.Join(err, writeOwner(ownerRecord, view))
	}
	defer func() { err = errors.Join(err, closeReservation(b, ownerRecord)) }()
	if ctx.Err() != nil {
		return nil
	}

	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer ln.Close()
	if err := os.Chmod(sock, 0600); err != nil {
		return err
	}
	view.Op = "ready"
	if err := writeOwner(ownerRecord, view); err != nil {
		return err
	}
	r := &runner{executor: protocol.Executor{Backend: b}, token: token, view: view, release: make(chan struct{})}
	return r.serve(ctx, ln, ownerRecord)
}
