package android

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

//go:embed helper/helper.dex
var helperDex []byte

const (
	helperProcess      = "nidus-device-helper"
	helperClass        = "dev.niduslabs.device.Helper"
	helperDevicePath   = "/data/local/tmp/nidus-device-helper.dex"
	helperStartTimeout = 20 * time.Second
	helperStopTimeout  = 5 * time.Second
	helperStderrLimit  = 2 << 10
)

// Waits for a helper left by a previous owner to exit by itself, then kills what remains.
const helperClearScript = `n=0
while pids=$(pidof ` + helperProcess + `); do
  [ $n -ge 40 ] && exit 1
  [ $n -eq 20 ] && kill -9 $pids
  n=$((n+1))
  sleep 0.1
done`

var errHelperStopped = fmt.Errorf("Android screen helper stopped; %w", protocol.ErrBackendStopped)

type helperResponse struct {
	id     int
	status string
	body   []byte
}

// androidHelper is the screen reader running on the device behind one adb process.
// Requests are serialized by the runner.
type androidHelper struct {
	cmd       *exec.Cmd
	stdin     *os.File
	responses chan helperResponse
	closing   chan struct{}
	closeOnce sync.Once
	exited    chan struct{}
	exitErr   error
	stderr    *tailWriter
	lastID    int
}

type tailWriter struct {
	mu   sync.Mutex
	data []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if excess := len(t.data) - helperStderrLimit; excess > 0 {
		t.data = t.data[excess:]
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.data))
}

func (a *androidBackend) startHelper(ctx context.Context) (*androidHelper, error) {
	// A recording or trace whose session and recorder were both killed is still on the device.
	clear := helperClearScript
	if a.phone {
		clear += "\n" + phoneRecordClearScript
	}
	if _, err := a.run(ctx, "shell", clear+"\n"+traceClearScript+"\nrm -f "+recordDevicePrefix+"*.mp4"); err != nil {
		return nil, fmt.Errorf("check for an earlier Android screen helper: %w", err)
	}
	directory, err := os.MkdirTemp("", "nidus-device-helper-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	dex := filepath.Join(directory, "helper.dex")
	if err := os.WriteFile(dex, helperDex, 0600); err != nil {
		return nil, err
	}
	if _, err := a.run(ctx, "push", dex, helperDevicePath); err != nil {
		return nil, fmt.Errorf("push Android screen helper: %w", err)
	}

	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		inRead.Close()
		inWrite.Close()
		return nil, err
	}
	// This adb process holds the device lock until the helper has exited, even if the runner dies.
	args := []string{"-s", a.serial, "shell", "-T",
		"CLASSPATH=" + helperDevicePath, "exec", "app_process", "/", "--nice-name=" + helperProcess, helperClass, helperDevicePath}
	if a.phone {
		args = append(args, "phone")
	}
	cmd := exec.Command("adb", args...)
	cmd.ExtraFiles = []*os.File{a.lock}
	// Terminal signals go to the runner, which stops the helper in order.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin, cmd.Stdout = inRead, outWrite
	h := &androidHelper{
		cmd: cmd, stdin: inWrite,
		responses: make(chan helperResponse),
		closing:   make(chan struct{}),
		exited:    make(chan struct{}),
		stderr:    new(tailWriter),
	}
	cmd.Stderr = h.stderr
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Start()
	inRead.Close()
	outWrite.Close()
	if err != nil {
		inWrite.Close()
		outRead.Close()
		return nil, fmt.Errorf("start Android screen helper: %w", err)
	}

	ready := make(chan error, 1)
	go h.read(outRead, ready)
	select {
	case err = <-ready:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		stopErr := a.stopHelper(h)
		if detail := h.stderr.String(); detail != "" {
			err = fmt.Errorf("%w: %s", err, detail)
		}
		return nil, errors.Join(fmt.Errorf("Android screen helper did not start (another UiAutomation user may be connected): %w", err), stopErr)
	}
	return h, nil
}

func (h *androidHelper) read(out *os.File, ready chan<- error) {
	reader := bufio.NewReader(out)
	line, err := reader.ReadString('\n')
	if err == nil && !strings.HasPrefix(line, "ready ") {
		err = fmt.Errorf("unexpected greeting %q", line)
	}
	ready <- err
	for err == nil {
		var response helperResponse
		response, err = readHelperResponse(reader)
		if err != nil {
			break
		}
		select {
		case h.responses <- response:
		case <-h.closing:
		}
	}
	// A broken stream cannot be resynchronized. Closing stdin makes the helper exit.
	h.stdin.Close()
	io.Copy(io.Discard, reader)
	out.Close()
	h.exitErr = h.cmd.Wait()
	close(h.exited)
}

func readHelperResponse(reader *bufio.Reader) (helperResponse, error) {
	header, err := reader.ReadSlice('\n')
	if err != nil {
		return helperResponse{}, err
	}
	fields := strings.Fields(string(header))
	if len(fields) != 3 || (fields[0] != "ok" && fields[0] != "err" && fields[0] != "unsent" && fields[0] != "untyped" && fields[0] != "refused") {
		return helperResponse{}, errors.New("invalid helper response header")
	}
	id, idErr := strconv.Atoi(fields[1])
	size, sizeErr := strconv.Atoi(fields[2])
	if idErr != nil || sizeErr != nil || size < 0 || size > maxUIXML {
		return helperResponse{}, errors.New("invalid helper response header")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(reader, body); err != nil {
		return helperResponse{}, err
	}
	return helperResponse{id: id, status: fields[0], body: body}, nil
}

func (h *androidHelper) stoppedError() error {
	if detail := h.stderr.String(); detail != "" {
		return fmt.Errorf("%w (%s)", errHelperStopped, detail)
	}
	return errHelperStopped
}

func (h *androidHelper) alive() bool {
	select {
	case <-h.exited:
		return false
	default:
		return true
	}
}

// send writes one request. An error means the helper never got it.
func (h *androidHelper) send(request string) (int, error) {
	if !h.alive() {
		return 0, h.stoppedError()
	}
	h.lastID++
	if _, err := fmt.Fprintf(h.stdin, "%d %s\n", h.lastID, request); err != nil {
		return 0, h.stoppedError()
	}
	return h.lastID, nil
}

func (h *androidHelper) receive(ctx context.Context, id int) (helperResponse, error) {
	for {
		select {
		case response := <-h.responses:
			// An earlier request may have timed out before its answer arrived.
			if response.id == id {
				return response, nil
			}
		case <-h.exited:
			return helperResponse{}, h.stoppedError()
		case <-ctx.Done():
			return helperResponse{}, ctx.Err()
		}
	}
}

// query makes a request that sends no input. A read the helper refused, because the phone's
// screen is off or locked, returns the helper's reason as it is.
func (h *androidHelper) query(ctx context.Context, request string) ([]byte, error) {
	id, err := h.send(request)
	if err != nil {
		return nil, err
	}
	response, err := h.receive(ctx, id)
	if err != nil {
		return nil, err
	}
	switch response.status {
	case "ok":
		return response.body, nil
	case "refused":
		return nil, errors.New(string(response.body))
	}
	return nil, fmt.Errorf("Android screen read failed: %s", response.body)
}

// input makes a request that sends input. Once the helper has the request, any failure except
// its own "unsent" and "untyped" answers leaves the outcome unknown.
func (h *androidHelper) input(ctx context.Context, request string) ([]byte, error) {
	id, err := h.send(request)
	if err != nil {
		return nil, err
	}
	response, err := h.receive(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			// The helper might still be about to send it. Closing stdin makes it exit.
			h.stdin.Close()
		}
		return nil, fmt.Errorf("no answer from the Android helper: %v", err)
	}
	switch response.status {
	case "ok":
		return response.body, nil
	case "unsent":
		return nil, fmt.Errorf("%w: %s", protocol.ErrNotSent, response.body)
	case "untyped":
		return nil, fmt.Errorf("%w: %s", protocol.ErrNotTyped, response.body)
	}
	return nil, fmt.Errorf("Android input failed: %s", response.body)
}

func (a *androidBackend) stopHelper(h *androidHelper) error {
	clean := h.alive()
	h.closeOnce.Do(func() { close(h.closing) })
	h.stdin.Close()
	timer := time.NewTimer(helperStopTimeout)
	defer timer.Stop()
	select {
	case <-h.exited:
		if clean && h.exitErr == nil {
			return nil
		}
	case <-timer.C:
	}
	// adb did not confirm a normal exit, so ask the device.
	ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
	defer cancel()
	_, err := a.run(ctx, "shell", helperClearScript+"\nrm -f "+helperDevicePath)
	if h.alive() {
		h.cmd.Process.Kill()
		<-h.exited
	}
	if err != nil {
		if a.phone && a.disconnected() {
			// Nothing can be asked of an unplugged phone. The next session clears what was left.
			return nil
		}
		return fmt.Errorf("could not confirm the Android screen helper stopped: %w", err)
	}
	return nil
}
