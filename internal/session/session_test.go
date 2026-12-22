package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

type fakeBackend struct {
	call  func(context.Context, protocol.Command) (protocol.Result, error)
	close func() error
}

func (b fakeBackend) Call(ctx context.Context, request protocol.Command) (protocol.Result, error) {
	return b.call(ctx, request)
}

func (b fakeBackend) Close() error {
	if b.close != nil {
		return b.close()
	}
	return nil
}

func TestStatusWhileTapWaits(t *testing.T) {
	verifyStarted := make(chan struct{})
	verifyRelease := make(chan struct{})
	tapped := false
	var verifying sync.Once
	r := &runner{
		view:  Status{Device: "android:emulator-5554", Owner: "test", Op: "ready", Reserved: true},
		token: "test",
		executor: protocol.Executor{Backend: fakeBackend{call: func(ctx context.Context, request protocol.Command) (protocol.Result, error) {
			if request.Op == "tap" {
				tapped = true
				return protocol.Result{}, nil
			}
			if !tapped {
				return fakeSnapshot("Open"), nil
			}
			verifying.Do(func() { close(verifyStarted) })
			select {
			case <-verifyRelease:
				return fakeSnapshot("Details"), nil
			case <-ctx.Done():
				return protocol.Result{}, ctx.Err()
			}
		}}},
	}
	defer close(verifyRelease)
	opening := r.executor.Execute(context.Background(), protocol.Request{Op: "see"})
	if opening.Failure != nil {
		t.Fatal(opening.Failure)
	}
	ref := opening.Elements[0].Ref
	tap := httptest.NewRequest("POST", "/call", strings.NewReader(`{"op":"tap","ref":"`+ref+`","expect":"Details"}`))
	tap.Header.Set("Authorization", "Bearer test")
	go r.call(httptest.NewRecorder(), tap)
	select {
	case <-verifyStarted:
	case <-time.After(time.Second):
		t.Fatal("tap never began verifying")
	}
	statusDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		status := httptest.NewRecorder()
		r.status(status, httptest.NewRequest("GET", "/status", nil))
		statusDone <- status
	}()
	select {
	case status := <-statusDone:
		if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"owner":"test","op":"tap","busy":true`) {
			t.Fatalf("unexpected status: %d %s", status.Code, status.Body)
		}
	case <-time.After(time.Second):
		t.Fatal("status blocked on the active tap")
	}
}

func TestStatusAfterRunnerIsKilled(t *testing.T) {
	const fixture = "NIDUS_DEVICE_STATUS_FIXTURE"
	device := "android:emulator-5554"
	if directory := os.Getenv(fixture); directory != "" {
		lockpath := filepath.Join(directory, "device.lock")
		lock, err := os.OpenFile(lockpath, os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := flock(lock); err != nil {
			t.Fatal(err)
		}
		child := exec.Command("/bin/sleep", "30")
		child.ExtraFiles = []*os.File{lock}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		if err := writeOwner(ownerPath(lockpath), Status{Device: device, Owner: "test", Op: "ready", Reserved: true}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "pid.tmp"), []byte(strconv.Itoa(child.Process.Pid)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(directory, "pid.tmp"), filepath.Join(directory, "pid")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		return
	}

	directory := t.TempDir()
	lockpath := filepath.Join(directory, "device.lock")
	if err := os.WriteFile(lockpath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	owner := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStatusAfterRunnerIsKilled$")
	owner.Env = append(os.Environ(), fixture+"="+directory)
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if owner.ProcessState == nil {
			owner.Process.Kill()
			owner.Wait()
		}
	})
	var child *os.Process
	for child == nil {
		data, err := os.ReadFile(filepath.Join(directory, "pid"))
		if err == nil {
			pid, err := strconv.Atoi(string(data))
			if err != nil {
				t.Fatal(err)
			}
			if child, err = os.FindProcess(pid); err != nil {
				t.Fatal(err)
			}
			break
		}
		if ctx.Err() != nil {
			t.Fatal("owner did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	alive := true
	t.Cleanup(func() {
		if alive {
			child.Kill()
		}
	})
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	owner.Wait()

	held := Status{Device: device, Owner: "test", Op: "unavailable", Reserved: true}
	if status, err := statusWithoutSocket(device, lockpath); err != nil || !reflect.DeepEqual(status, held) {
		t.Fatalf("with a child holding the lock: %+v, %v", status, err)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	alive = false
	free := Status{Device: device, Op: "unreserved"}
	for {
		status, err := statusWithoutSocket(device, lockpath)
		if err == nil && reflect.DeepEqual(status, free) {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("with the lock free: %+v, %v", status, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(ownerPath(lockpath)); err != nil {
		t.Fatalf("status changed the owner record: %v", err)
	}
}

func TestStatusNeverFailsAReservation(t *testing.T) {
	lockpath := filepath.Join(t.TempDir(), "device.lock")
	if err := os.WriteFile(lockpath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	stopped := make(chan error, 1)
	go func() {
		for {
			select {
			case <-done:
				stopped <- nil
				return
			default:
			}
			if _, err := statusWithoutSocket("android:emulator-5554", lockpath); err != nil {
				stopped <- err
				return
			}
		}
	}()
	for attempt := range 5000 {
		lock, err := os.OpenFile(lockpath, os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		err = flock(lock)
		lock.Close()
		if err != nil {
			t.Fatalf("reservation %d failed during status checks: %v", attempt, err)
		}
	}
	close(done)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}

func TestReleaseDrainsActiveCall(t *testing.T) {
	// The server's shutdown waits up to 5 s for a connection the client dialed and never used.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	started := make(chan struct{})
	finish := make(chan struct{})
	view := Status{Device: "android:emulator-5554", Owner: "test", Op: "ready", Reserved: true}
	r := &runner{view: view, token: "test", release: make(chan struct{}),
		executor: protocol.Executor{Backend: fakeBackend{call: func(ctx context.Context, _ protocol.Command) (protocol.Result, error) {
			close(started)
			select {
			case <-finish:
				return fakeSnapshot("Open"), nil
			case <-ctx.Done():
				return protocol.Result{}, ctx.Err()
			}
		}}},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	record := filepath.Join(t.TempDir(), "device.lock.owner")
	if err := writeOwner(record, view); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() {
		err := r.serve(ctx, ln, record)
		stopped <- errors.Join(err, closeReservation(r.executor.Backend, record))
	}()
	baseURL := "http://" + ln.Addr().String()
	post := func(path, token, body string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", baseURL+path, strings.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.StatusCode, nil
	}
	if code, err := post("/release", "wrong", ""); err != nil || code != http.StatusUnauthorized {
		t.Fatalf("unauthorized release: %d, %v", code, err)
	}
	callDone := make(chan error, 1)
	go func() {
		code, err := post("/call", "test", `{"op":"see"}`)
		if err == nil && code != http.StatusOK {
			err = fmt.Errorf("call returned %d", code)
		}
		callDone <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("call never reached the backend")
	}
	if code, err := post("/release", "test", ""); err != nil || code != http.StatusAccepted {
		t.Fatalf("authorized release: %d, %v", code, err)
	}
	status := httptest.NewRecorder()
	r.status(status, httptest.NewRequest("GET", "/status", nil))
	if !strings.Contains(status.Body.String(), `"op":"releasing","busy":true`) {
		t.Fatalf("release status: %s", status.Body)
	}
	select {
	case err := <-stopped:
		t.Fatalf("runner stopped before the call drained: %v", err)
	default:
	}
	close(finish)
	select {
	case err := <-callDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("call did not complete")
	}

	request := httptest.NewRequest("POST", "/call", strings.NewReader(`{"op":"see"}`))
	request.Header.Set("Authorization", "Bearer test")
	response := httptest.NewRecorder()
	r.call(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("a call passed admission after release: %d", response.Code)
	}

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("runner did not stop after the call drained")
	}
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reservation record remained after cleanup: %v", err)
	}
}

func TestFailedBackendCloseKeepsReservation(t *testing.T) {
	record := filepath.Join(t.TempDir(), "device.lock.owner")
	if err := writeOwner(record, Status{Owner: "test", Reserved: true}); err != nil {
		t.Fatal(err)
	}
	closeErr := errors.New("cleanup failed")
	b := fakeBackend{close: func() error { return closeErr }}
	if err := closeReservation(b, record); !errors.Is(err, closeErr) {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("reservation record was lost after failed cleanup: %v", err)
	}
}

func fakeSnapshot(label string) protocol.Result {
	return protocol.Result{FrameUnit: "px", Elements: []protocol.Element{
		{Label: label, X: 10, Y: 20, Width: 20, Height: 20},
	}}
}
