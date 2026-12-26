package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/trail"
	"niduslabs.dev/device/internal/version"
)

const (
	maxResponseBytes = 8 << 20
	useTimeout       = 6 * time.Minute
	doneTimeout      = 30 * time.Second
	orphanWait       = 60 * time.Second
	orphanPoll       = 200 * time.Millisecond
)

// Error is a failure with a stable code for --json and a message for people.
type Error struct {
	Code    string
	Message string
	// Exit is the command's exit status, or 0 for the usual one.
	Exit int
}

func (e *Error) Error() string { return e.Message }

// Use reserves a device in a detached runner process and returns the session id once it is ready.
// keep is how long the session may go without a call, or 0 for the default.
func Use(target, owner string, keep time.Duration) (id, device string, err error) {
	if err := checkUse(owner, keep); err != nil {
		return "", "", err
	}
	if device, err = resolveTarget(context.Background(), target); err != nil {
		return "", "", err
	}
	return useResolved(device, owner, keep)
}

func checkUse(owner string, keep time.Duration) error {
	if strings.TrimSpace(owner) == "" {
		return &Error{Code: "usage", Message: "Say who is using the device: device use ios|android --as <name>"}
	}
	if keep != 0 {
		return checkKeep(keep)
	}
	return nil
}

func useResolved(device, owner string, keep time.Duration) (id, _ string, err error) {
	if err := errQueued(device); err != nil {
		return "", "", err
	}
	return start(context.Background(), device, owner, keep)
}

// start runs a session's runner and waits until it is ready. If ctx ends first, the reservation is
// given up.
func start(ctx context.Context, device, owner string, keep time.Duration) (id, _ string, err error) {
	dir, err := stateDir()
	if err != nil {
		return "", "", err
	}
	pruneRecords(time.Now())
	trail.Clean(trail.Dir(dir), time.Now())
	if id, err = newID(); err != nil {
		return "", "", err
	}
	config, err := json.Marshal(launch{Device: device, Owner: owner, ID: id, Token: rand.Text(), Keep: keep, Trail: trailTarget(ctx, trail.Dir(dir), device)})
	if err != nil {
		return "", "", err
	}
	executable, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	_, lockpath, err := paths(device)
	if err != nil {
		return "", "", err
	}
	logPath := strings.TrimSuffix(lockpath, ".lock") + ".log"
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return "", "", err
	}
	defer log.Close()
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		return "", "", err
	}
	defer readEnd.Close()

	command := exec.Command(executable, RunnerArgument)
	command.Dir = dir
	command.Stdin = bytes.NewReader(config)
	command.Stdout, command.Stderr = log, log
	command.ExtraFiles = []*os.File{writeEnd}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = command.Start()
	writeEnd.Close()
	if err != nil {
		return "", "", fmt.Errorf("start the session runner: %w", err)
	}

	readEnd.SetReadDeadline(time.Now().Add(useTimeout))
	defer context.AfterFunc(ctx, func() { readEnd.SetReadDeadline(time.Now()) })()
	var message readiness
	err = json.NewDecoder(readEnd).Decode(&message)
	if ctx.Err() != nil {
		return "", "", stoppedError(ctx, abandon(command, readEnd, id))
	}
	if err != nil {
		command.Process.Signal(syscall.SIGTERM)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return "", "", &Error{Code: "use_failed", Message: fmt.Sprintf("%s was not ready after %s. Log: %s", device, Span(useTimeout), logPath)}
		}
		return "", "", &Error{Code: "use_failed", Message: "The session runner exited before it was ready. Log: " + logPath}
	}
	if message.Code != "" {
		command.Wait()
		return "", "", &Error{Code: message.Code, Message: message.Error}
	}
	return id, device, command.Process.Release()
}

// abandon gives up a session whose runner may be anywhere in its start. The runner is not killed,
// because a warm one it is taking over would stay reserved. Without a reader for its report it ends
// the session itself. If it reported just before, the session's record is there and done ends it.
// It returns what to say about the device.
func abandon(command *exec.Cmd, readEnd *os.File, id string) string {
	readEnd.Close()
	if current, err := readRecord(id); err == nil && current.Ended == "" {
		if freed, outcome := giveUp(id); freed {
			return outcome
		}
	}
	exited := make(chan struct{})
	go func() {
		command.Wait()
		close(exited)
	}()
	select {
	case <-exited:
		return nothingReserved
	case <-time.After(abandonWait):
		return stillStarting
	}
}

// Call runs one request in a session. A failed action comes back in the response; the error is
// for everything that kept the request from being answered.
func Call(id string, request protocol.Request) (protocol.Response, error) {
	if err := request.Validate(); err != nil {
		return protocol.Response{}, &Error{Code: "usage", Message: err.Error()}
	}
	session, sock, err := open(id)
	if err != nil {
		return protocol.Response{}, err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return protocol.Response{}, err
	}
	timeout := responseTimeout
	if request.Op == "run" {
		timeout = flowTimeout
	}
	status, data, err := send(sock, "POST", "/call", session.Token, body, timeout)
	if err != nil {
		if unreachable(err) {
			return protocol.Response{}, endedError(id)
		}
		// A session expires only between calls, so one whose connection it closed was not run.
		if current, err := readRecord(id); err == nil && current.Ended == endedExpired {
			return protocol.Response{}, errEnded(id, current)
		}
		if request.Op == "see" || request.Op == "shot" {
			return protocol.Response{}, &Error{Code: "read_failed", Message: "The runner did not answer."}
		}
		return protocol.Response{}, &Error{Code: "outcome_unknown", Message: fmt.Sprintf("%s may or may not have reached the device: the runner did not answer.\nRun see before trying again.", request.Op)}
	}
	if status == http.StatusUnauthorized {
		return protocol.Response{}, endedError(id)
	}
	// A runner refuses a request it doesn't know before it touches the device.
	if status == http.StatusBadRequest && session.Version != version.Version {
		return protocol.Response{}, errOutdated(id, session.Version)
	}
	var response protocol.Response
	if len(data) > maxResponseBytes || json.Unmarshal(data, &response) != nil {
		return protocol.Response{}, errors.New("the runner's response is invalid or too large")
	}
	// The runner refuses calls once release has begun, which is also how a call meets an expiry.
	if status == http.StatusConflict {
		if current, err := readRecord(id); err == nil && current.Ended != "" {
			return protocol.Response{}, errEnded(id, current)
		}
	}
	return response, nil
}

// Done ends a session and waits until the device is free again.
func Done(id string) (device string, err error) {
	session, sock, err := open(id)
	if err != nil {
		return "", err
	}
	_, lockpath, err := paths(session.Device)
	if err != nil {
		return "", err
	}
	before, beforeErr := readOwner(lockpath)
	status, _, err := send(sock, "POST", "/release?warm=1", session.Token, nil, doneTimeout+parkTimeout)
	if unreachable(err) || status == http.StatusUnauthorized {
		return "", endedError(id)
	}
	if err != nil {
		return "", err
	}
	// The runner is kept for the next session, and the device is free already.
	if status == http.StatusOK {
		return session.Device, nil
	}
	for deadline := time.Now().Add(doneTimeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		held, err := lockHeld(lockpath)
		if err != nil {
			return "", err
		}
		// The next in line can take the lock between two looks. Its owner record has another start.
		after, ownerErr := readOwner(lockpath)
		taken := beforeErr == nil && ownerErr == nil && !after.Since.Equal(before.Since)
		if !held || taken {
			if problem := Problem(id); problem != "" {
				return "", &Error{Code: "not_restored", Message: "Released " + session.Device + ", but " + problem}
			}
			return session.Device, nil
		}
	}
	return "", &Error{Code: "cleanup_slow", Message: fmt.Sprintf("Session %s is ending, but %s is still cleaning up after %s. Run device to see when it is free.", id, session.Device, Span(doneTimeout))}
}

// Problem is what the person has to know about how a session started or ended, or empty.
func Problem(id string) string {
	current, err := readRecord(id)
	if err != nil {
		return ""
	}
	return current.Problem
}

func open(id string) (record, string, error) {
	session, err := readRecord(id)
	if err != nil {
		return record{}, "", err
	}
	if session.Ended != "" {
		return record{}, "", errEnded(id, session)
	}
	sock, _, err := paths(session.Device)
	return session, sock, err
}

// endedError explains a session whose runner no longer answers to it.
func endedError(id string) error {
	if current, err := readRecord(id); err == nil && current.Ended != "" {
		return errEnded(id, current)
	}
	return errEnded(id, record{Ended: endedStopped})
}

// List returns the devices that are reserved now or waited for.
func List() ([]Status, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	records, err := filepath.Glob(filepath.Join(dir, "*.lock.owner"))
	if err != nil {
		return nil, err
	}
	tickets, err := liveTickets(filepath.Join(dir, "*.lock"))
	if err != nil {
		return nil, err
	}
	queues := map[string][]ticket{}
	for _, waiting := range tickets {
		queues[waiting.Device] = append(queues[waiting.Device], waiting)
	}
	var reserved []Status
	for _, path := range records {
		lockpath := strings.TrimSuffix(path, ".owner")
		data, err := os.ReadFile(path)
		var recorded Status
		if err != nil || json.Unmarshal(data, &recorded) != nil || recorded.Device == "" {
			continue
		}
		view, err := statusOf(recorded.Device, strings.TrimSuffix(lockpath, ".lock")+".sock", lockpath)
		if err != nil {
			return nil, err
		}
		if view.Reserved {
			reserved = append(reserved, withQueue(view, queues[view.Device]))
			delete(queues, view.Device)
		}
	}
	for _, device := range slices.Sorted(maps.Keys(queues)) {
		reserved = append(reserved, withQueue(Status{Device: device, Op: opUnreserved}, queues[device]))
	}
	return reserved, nil
}

// statusOf asks the device's runner who holds it, and falls back to the lock and owner record.
func statusOf(device, sock, lockpath string) (Status, error) {
	status, data, err := send(sock, "GET", "/status", "", nil, readTimeout)
	if err == nil && status == http.StatusOK {
		var view Status
		if json.Unmarshal(data, &view) == nil {
			return view, nil
		}
	}
	return statusWithoutSocket(device, lockpath)
}

// unreachable reports that no runner accepted the connection, so nothing was sent.
func unreachable(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

func send(sock, method, path, token string, body []byte, timeout time.Duration) (int, []byte, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: readTimeout}).DialContext(ctx, "unix", sock)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequest(method, "http://unix"+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if method == "POST" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Transport: transport, Timeout: timeout}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	return resp.StatusCode, data, err
}
