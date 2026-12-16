package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

type fakeBackend struct {
	call  func(context.Context, protocol.Request) (protocol.Result, error)
	close func() error
}

func (b fakeBackend) Call(ctx context.Context, request protocol.Request) (protocol.Result, error) {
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
	r := &runner{
		view:  statusView{Device: "android:emulator-5554", Owner: "test", Op: "ready", Reserved: true},
		token: "test",
		executor: protocol.Executor{Backend: fakeBackend{call: func(ctx context.Context, request protocol.Request) (protocol.Result, error) {
			if request.Op == "tap" {
				tapped = true
				return protocol.Result{}, nil
			}
			if !tapped {
				return fakeSnapshot("Open"), nil
			}
			close(verifyStarted)
			select {
			case <-verifyRelease:
				return fakeSnapshot("Details"), nil
			case <-ctx.Done():
				return protocol.Result{}, ctx.Err()
			}
		}}},
	}
	defer close(verifyRelease)
	opening, failed := r.executor.Execute(context.Background(), protocol.Request{Op: "snapshot"})
	if failed != nil {
		t.Fatal(failed)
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

func TestStatusFallbackDoesNotOpenLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.lock")
	// This path cannot be opened as a lock file.
	if err := os.Symlink("device.lock", path); err != nil {
		t.Fatal(err)
	}
	device := "android:emulator-5554"
	if status, err := statusWithoutSocket(device, path); err != nil || status.Reserved {
		t.Fatalf("missing reservation: %#v, %v", status, err)
	}
	record := path + ".owner"
	if err := writeOwner(record, statusView{Device: device, Owner: "test", Op: "starting", Reserved: true}); err != nil {
		t.Fatal(err)
	}
	if status, err := statusWithoutSocket(device, path); err != nil || !status.Reserved || status.Owner != "test" || status.Op != "starting" {
		t.Fatalf("starting reservation: %#v, %v", status, err)
	}
}

func TestReleaseDrainsActiveCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := make(chan struct{})
	finish := make(chan struct{})
	view := statusView{Device: "android:emulator-5554", Owner: "test", Op: "ready", Reserved: true}
	r := &runner{view: view, token: "test", release: make(chan struct{}),
		executor: protocol.Executor{Backend: fakeBackend{call: func(ctx context.Context, _ protocol.Request) (protocol.Result, error) {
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
		code, err := post("/call", "test", `{"op":"snapshot"}`)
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

	request := httptest.NewRequest("POST", "/call", strings.NewReader(`{"op":"snapshot"}`))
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
	if err := writeOwner(record, statusView{Owner: "test", Reserved: true}); err != nil {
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
