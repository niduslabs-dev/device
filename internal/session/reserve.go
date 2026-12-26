package session

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"niduslabs.dev/device/internal/android"
	"niduslabs.dev/device/internal/ios"
	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/settings"
	"niduslabs.dev/device/internal/trail"
	"niduslabs.dev/device/internal/version"
)

const (
	// RunnerArgument is the hidden first argument that makes the binary a session's runner.
	RunnerArgument = "__run"
	reportFD       = 3
)

// launch is what `use` hands its runner over stdin. The token travels only here.
type launch struct {
	Device string `json:"device"`
	Owner  string `json:"owner"`
	ID     string `json:"id"`
	Token  string `json:"token"`
	// Keep is how long the session may go without a call, or 0 for the default.
	Keep time.Duration `json:"keep,omitempty"`
	// Trail is the device as the trail's settings know it.
	Trail trail.Target `json:"trail,omitzero"`
}

// readiness is the runner's one message back to `use`. An empty error means ready.
type readiness struct {
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

func newBackend(device string, lock *os.File) (protocol.Backend, error) {
	platform, id, _ := strings.Cut(device, ":")
	if platform == "ios" {
		return ios.New(id, lock)
	}
	return android.New(id, lock)
}

// RunDetached is the body of a session's runner process. It reports readiness on reportFD,
// then answers calls until the session is done, expires or is signalled.
func RunDetached() error {
	return RunDetachedWith(newBackend)
}

// RunDetachedWith is RunDetached with another way to open a device, for tests.
func RunDetachedWith(open func(string, *os.File) (protocol.Backend, error)) error {
	// Without this, every process the runner starts would inherit the pipe, adb's server included.
	syscall.CloseOnExec(reportFD)
	pipe := os.NewFile(reportFD, "readiness")
	var reported bool
	report := func(message readiness) error {
		if reported {
			return nil
		}
		reported = true
		return errors.Join(json.NewEncoder(pipe).Encode(message), pipe.Close())
	}
	var config launch
	if err := json.NewDecoder(os.Stdin).Decode(&config); err != nil {
		return errors.New("read session configuration")
	}
	err := serve(config, open, report)
	if err != nil {
		var coded *Error
		message := readiness{Code: "use_failed", Error: err.Error()}
		if errors.As(err, &coded) {
			message = readiness{Code: coded.Code, Error: coded.Message}
		}
		report(message)
	}
	return err
}

func serve(config launch, open func(string, *os.File) (protocol.Backend, error), report func(readiness) error) (err error) {
	device, err := normalizeDevice(config.Device)
	if err != nil {
		return err
	}
	if config.Token == "" || strings.TrimSpace(config.Owner) == "" || !IsID(config.ID) {
		return errors.New("incomplete session configuration")
	}
	sock, lockpath, err := paths(device)
	if err != nil {
		return err
	}
	lock, err := acquire(config, device, sock, lockpath)
	if errors.Is(err, errAdopted) {
		if report(readiness{}) != nil {
			// Nobody is waiting for the id, so nobody could use or end this session.
			send(sock, "POST", "/release", config.Token, nil, readTimeout)
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	ownerRecord := ownerPath(lockpath)
	waited := waitedIdle()
	view := Status{Device: device, Owner: config.Owner, Op: opStarting, Reserved: true, Since: time.Now().Round(0), Keep: keepText(config.Keep), KeepWaited: limitText(waited)}
	if err := writeOwner(ownerRecord, view); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b, err := open(device, lock)
	if err != nil {
		os.Remove(ownerRecord)
		return err
	}
	var r *runner
	defer func() {
		closeErr := closeReservation(b, ownerRecord)
		var unrestored *settings.RestoreError
		if errors.As(closeErr, &unrestored) && r != nil {
			// Written while the lock is still held, so done finds it once the device is free.
			r.recordProblem(unrestored.Error())
		}
		err = errors.Join(err, closeErr)
	}()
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
	view.Op, view.Since = opReady, time.Now().Round(0)
	view.Acted = view.Since
	if err := writeOwner(ownerRecord, view); err != nil {
		return err
	}
	id, idle := config.ID, idleLimit(config.Keep)
	saved := trailEnabled(config.Trail)
	problem := ""
	if restorer, ok := b.(interface{ RestoreProblem() error }); ok && restorer.RestoreProblem() != nil {
		problem = restorer.RestoreProblem().Error()
	}
	if err := writeRecord(id, record{Device: device, Token: config.Token, Version: version.Version, Problem: problem, Idle: idle, KeepWaited: waited, Trail: config.Trail.Phone && saved}); err != nil {
		return err
	}
	mark := func(how, problem string) {
		writeEnded(id, device, how, problem, idle, waited)
	}
	if err := report(readiness{}); err != nil {
		// Nobody is waiting for the id, so nobody could use or end this session.
		mark(endedStopped, "")
		return nil
	}
	r = &runner{
		executor: protocol.Executor{Backend: b, Observe: saved}, token: config.Token, view: view,
		idle: idle, release: make(chan struct{}), ended: mark,
		waitedIdle: waited, lockpath: lockpath,
	}
	if saved {
		r.trail = startTrail(device, config.Owner, config.Trail)
	}
	if parker, ok := b.(protocol.Parker); ok {
		r.parker, r.warm, r.binary = parker, warmTime(), binaryKey()
	}
	return r.serve(ctx, ln, ownerRecord)
}

// errAdopted says that a warm runner has become the session, so there is nothing to start.
var errAdopted = errors.New("a warm runner took the session")

// acquire takes the device lock, or hands the session to the warm runner that holds it. A lock left behind by a killed runner frees itself once the
// runner's children have stopped, so that case is waited out; a live owner is reported at once.
func acquire(config launch, device, sock, lockpath string) (*os.File, error) {
	lock, err := os.OpenFile(lockpath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(orphanWait)
	for {
		err := flock(lock)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, ErrBusy) {
			lock.Close()
			return nil, err
		}
		view, statusErr := statusOf(device, sock, lockpath)
		if statusErr == nil && view.Op == opWarm && adopt(config, sock) {
			lock.Close()
			return nil, errAdopted
		}
		// A warm runner that refused is on its way out, or was taken by another use a moment ago.
		orphaned := statusErr == nil && (view.Op == opUnavailable || view.Op == opReleasing || view.Op == opUnreserved || view.Op == opParking || view.Op == opWarm)
		if !orphaned || time.Now().After(deadline) {
			lock.Close()
			return nil, &Error{Code: "busy", Message: view.Describe(time.Now())}
		}
		time.Sleep(orphanPoll)
	}
}
