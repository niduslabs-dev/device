package ios

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	typedText = "hunter2 typed"
	// promptly is far below the time xcodebuild takes to exit after its runner died.
	promptly = 500 * time.Millisecond
	// typedLog is what XCTest can write about typed text: a step, and a failure that quotes it.
	typedLog = "    t =     3.10s Type '" + typedText + "' into TextField\n" +
		"/src/Runner.swift:546: error: -[NidusDevice.Runner testServe] : Failed to synthesize event: could not type \"" + typedText + "\"\n"
)

// mortalRunner is a backend whose runner answers commands until it gets the op in diesOn, and then
// closes its connection. Its xcodebuild is a process that lingers for 20 s unless it is killed.
func mortalRunner(t *testing.T, diesOn, log string) (_ *iosBackend, die func()) {
	t.Helper()
	lock, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	reservation := lock.Name() + ".ios"
	dir := filepath.Join(reservation, "session-1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xcodebuild.log"), []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	xcodebuild := exec.Command("/bin/sleep", "20")
	if err := xcodebuild.Start(); err != nil {
		t.Fatal(err)
	}
	backend := &iosBackend{
		device: "SIM", lock: lock, reservation: reservation, dir: dir,
		stopped: make(chan struct{}), stopHeartbeat: make(chan struct{}),
		kill: func() { xcodebuild.Process.Kill() },
	}
	go func() {
		backend.exitErr = xcodebuild.Wait()
		close(backend.stopped)
	}()
	ours, runner := net.Pipe()
	backend.serve(ours)
	t.Cleanup(func() {
		runner.Close()
		xcodebuild.Process.Kill()
		<-backend.stopped
	})
	go func() {
		lines := bufio.NewReader(runner)
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return
			}
			var command struct {
				ID int    `json:"id"`
				Op string `json:"op"`
			}
			json.Unmarshal(line, &command)
			switch command.Op {
			case diesOn:
				runner.Close()
				return
			case "silent":
			default:
				json.NewEncoder(runner).Encode(map[string]any{"id": command.ID, "elements": []protocol.Element{
					{Role: "text-field", Label: "Name", X: 10, Y: 10, Width: 100, Height: 40, Blocks: true},
				}})
			}
		}
	}()
	return backend, func() {
		runner.Close()
		<-backend.disconnected
	}
}

func promptCall(t *testing.T, backend *iosBackend, op string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	_, err := backend.Call(ctx, protocol.Command{Op: op, Text: typedText})
	if took := time.Since(start); took > promptly {
		t.Errorf("%s took %s", op, took)
	}
	if err == nil {
		t.Fatalf("%s worked without a runner", op)
	}
	select {
	case <-backend.stopped:
		t.Fatalf("xcodebuild had already exited, so %s proves nothing", op)
	default:
	}
	return err
}

func assertStopped(t *testing.T, backend *iosBackend, err, want error) {
	t.Helper()
	message := err.Error()
	for _, sentinel := range []error{protocol.ErrBackendStopped, protocol.ErrStoppedDuringAction, protocol.ErrNotSent} {
		if errors.Is(err, sentinel) != (sentinel == want) {
			t.Errorf("wrong kind of error: %v", err)
		}
	}
	for _, part := range []string{"the runner on the simulator stopped", "done and reserve again", filepath.Join(backend.dir, "xcodebuild.log")} {
		if !strings.Contains(message, part) {
			t.Errorf("no %q in %q", part, message)
		}
	}
	for _, part := range []string{"timed out", "deadline", typedText} {
		if strings.Contains(message, part) {
			t.Errorf("%q in %q", part, message)
		}
	}
}

func TestRunnerDiesDuringACall(t *testing.T) {
	for op, want := range map[string]error{
		"tap": protocol.ErrStoppedDuringAction, "taps": protocol.ErrStoppedDuringAction, "fill": protocol.ErrStoppedDuringAction,
		"home": protocol.ErrStoppedDuringAction, "snapshot": protocol.ErrBackendStopped,
	} {
		t.Run(op, func(t *testing.T) {
			backend, _ := mortalRunner(t, op, typedLog)
			assertStopped(t, backend, promptCall(t, backend, op), want)
			for _, later := range []string{"snapshot", "tap", "fill", "stop"} {
				assertStopped(t, backend, promptCall(t, backend, later), protocol.ErrBackendStopped)
			}
		})
	}
}

func TestRunnerDiesBetweenCalls(t *testing.T) {
	backend, die := mortalRunner(t, "", "")
	die()
	assertStopped(t, backend, promptCall(t, backend, "tap"), protocol.ErrBackendStopped)
}

func TestExecutorReportsADeadRunner(t *testing.T) {
	backend, _ := mortalRunner(t, "fill", typedLog)
	executor := &protocol.Executor{Backend: backend}
	screen := executor.Execute(context.Background(), protocol.Request{Op: "see"})
	if screen.Failure != nil || len(screen.Elements) != 1 {
		t.Fatalf("%+v", screen)
	}
	request := protocol.Request{Op: "type", Ref: screen.Elements[0].Ref, Text: typedText}
	first := executor.Execute(context.Background(), request).Failure
	if first == nil || first.Code != "outcome_unknown" || !strings.Contains(first.Message, "type may or may not have reached the device") ||
		strings.Contains(first.Message, "Run see") || strings.Contains(first.Message, typedText) {
		t.Fatalf("%+v", first)
	}
	later := executor.Execute(context.Background(), protocol.Request{Op: "see"}).Failure
	if later == nil || later.Code != "backend_stopped" || !strings.Contains(later.Message, "the runner on the simulator stopped") {
		t.Fatalf("%+v", later)
	}
}

func TestTimeoutWithALiveRunner(t *testing.T) {
	backend, die := mortalRunner(t, "", "")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := backend.Call(ctx, protocol.Command{Op: "silent"}); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errRunnerGone) {
		t.Fatalf("got %v", err)
	}
	assertTimedOut := func() {
		t.Helper()
		err := promptCall(t, backend, "tap")
		if !errors.Is(err, protocol.ErrBackendStopped) || !strings.Contains(err.Error(), "timed out on an earlier action") {
			t.Fatalf("got %v", err)
		}
	}
	assertTimedOut()
	// The runner ends by itself after a timeout, which doesn't change what happened.
	die()
	assertTimedOut()
}

func TestDeadRunnerIsNotParkedAndCloseWaitsForXcodebuild(t *testing.T) {
	calls := fakeSimctl(t, "exit 0")
	backend, _ := mortalRunner(t, "tap", "")
	promptCall(t, backend, "tap")
	start := time.Now()
	if err := backend.Park(context.Background()); !errors.Is(err, errRunnerGone) {
		t.Fatalf("parked a dead runner: %v", err)
	}
	if took := time.Since(start); took > promptly {
		t.Errorf("Park took %s", took)
	}
	kill := backend.kill
	backend.kill = func() {
		if strings.Contains(calls(), "uninstall") {
			t.Error("the runner was removed before xcodebuild ended")
		}
		time.AfterFunc(promptly, kill)
	}
	if err := backend.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-backend.stopped:
	default:
		t.Fatal("Close returned while xcodebuild was running")
	}
	if took := time.Since(start); took < promptly {
		t.Fatalf("Close took %s, less than xcodebuild", took)
	}
	if !strings.Contains(calls(), "simctl uninstall SIM "+iosRunnerBundle) {
		t.Fatalf("simctl calls:\n%s", calls())
	}
	if _, err := os.Stat(backend.reservation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the reservation is still there: %v", err)
	}
}

func TestRunnerDiesWhileParking(t *testing.T) {
	fakeSimctl(t, "exit 0")
	backend, _ := mortalRunner(t, "reset", "")
	if err := backend.Park(context.Background()); !errors.Is(err, errRunnerGone) {
		t.Fatalf("got %v", err)
	}
}

func TestFailureReason(t *testing.T) {
	for name, test := range map[string]struct{ log, want string }{
		"none":           {"Testing started\n", ""},
		"empty":          {"", ""},
		"failure":        {typedLog + "Testing failed:\n", "Failed to synthesize event"},
		"last one":       {typedLog + "a.swift:1: error: -[A b] : Failed to get matching snapshot: No matches found\n", "Failed to get matching snapshot"},
		"restarted":      {"Restarting after unexpected exit, crash, or test timeout in Runner\n", "Restarting after unexpected exit, crash, or test timeout"},
		"typed only":     {"    t = 1s Type 'Failed to synthesize event' into it\n", ""},
		"unknown reason": {"a.swift:1: error: -[A b] : " + typedText + "\n", ""},
		"long log":       {strings.Repeat("noise\n", iosLogTailBytes) + typedLog, "Failed to synthesize event"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "log")
			if err := os.WriteFile(path, []byte(test.log), 0600); err != nil {
				t.Fatal(err)
			}
			if got := failureReason(path); got != test.want {
				t.Fatalf("got %q", got)
			}
		})
	}
	if got := failureReason(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Fatalf("got %q", got)
	}
}
