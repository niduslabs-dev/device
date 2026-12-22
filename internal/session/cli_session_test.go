package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const fixtureRunner = "NIDUS_DEVICE_TEST_RUNNER"

// TestMain lets the test binary act as a session runner, so Use can be tested end to end.
func TestMain(m *testing.M) {
	if os.Getenv(fixtureRunner) != "" && len(os.Args) > 1 && os.Args[1] == RunnerArgument {
		if RunDetachedWith(openProbeBackend) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv(fixtureWaiter) != "" {
		os.Exit(waitAsProcess())
	}
	os.Exit(m.Run())
}

// openProbeBackend's screen reports what a child process of the runner can see. A device that is
// an iOS simulator gets a backend that can be kept warm.
func openProbeBackend(device string, _ *os.File) (protocol.Backend, error) {
	if slow, err := time.ParseDuration(os.Getenv(fixtureSlowStart)); err == nil {
		time.Sleep(slow)
	}
	if strings.HasPrefix(device, "ios:") {
		dir, err := stateDir()
		if err != nil {
			return nil, err
		}
		os.WriteFile(filepath.Join(dir, "runner-pid"), []byte(strconv.Itoa(os.Getpid())), 0600)
		return openProbeParker(dir), nil
	}
	if os.Getenv(fixtureTrail) != "" {
		return newTrailApp(), nil
	}
	if os.Getenv(fixtureUnrestored) != "" {
		return unrestoredBackend{fakeBackend{call: func(context.Context, protocol.Command) (protocol.Result, error) { return fakeSnapshot("Open"), nil }}}, nil
	}
	return fakeBackend{call: func(ctx context.Context, _ protocol.Command) (protocol.Result, error) {
		output, err := exec.CommandContext(ctx, "/bin/sh", "-c", `env; if { true >&3; } 2>/dev/null; then echo inherited-fd-3; fi`).Output()
		return fakeSnapshot(string(output)), err
	}}, nil
}

func useFixture(t *testing.T, idle string) string {
	t.Helper()
	// Unix socket paths are short, so the state directory can't live under t.TempDir().
	dir, err := os.MkdirTemp("/tmp", "nd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("NIDUS_DEVICE_STATE_DIR", dir)
	t.Setenv("NIDUS_DEVICE_TEST_IDLE", idle)
	t.Setenv(fixtureRunner, "1")
	return dir
}

func TestSessionLifecycle(t *testing.T) {
	dir := useFixture(t, "1m")
	id, _, err := Use("android:emulator-5554", "first", 0)
	if err != nil {
		t.Fatal(err)
	}
	ended := false
	t.Cleanup(func() {
		if !ended {
			Done(id)
		}
	})
	session, err := readRecord(id)
	if err != nil || session.Token == "" {
		t.Fatalf("session record: %v", err)
	}
	for path, mode := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, "sessions"): 0700, filepath.Join(dir, "sessions", id+".json"): 0600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s: %v, %v", path, info, err)
		}
	}

	_, _, err = Use("android:emulator-5554", "second", 0)
	if codeOf(err) != "busy" || !strings.Contains(err.Error(), `taken by "first"`) || !strings.Contains(err.Error(), "last acted") {
		t.Fatalf("second caller: %v", err)
	}
	if strings.Contains(err.Error(), id) || strings.Contains(err.Error(), session.Token) {
		t.Fatal("busy message reveals the session")
	}
	reserved, err := List()
	if err != nil || len(reserved) != 1 || reserved[0].Owner != "first" {
		t.Fatalf("list: %+v, %v", reserved, err)
	}

	response, err := Call(id, protocol.Request{Op: "see"})
	if err != nil || response.Failure != nil || len(response.Elements) != 1 {
		t.Fatalf("see: %+v, %v", response, err)
	}
	seen := response.Elements[0].Label
	if strings.Contains(seen, session.Token) {
		t.Fatal("a child of the runner inherited the token")
	}
	if strings.Contains(seen, "inherited-fd-3") {
		t.Fatal("a child of the runner inherited the readiness pipe")
	}

	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
	ended = true
	if _, err := Call(id, protocol.Request{Op: "see"}); codeOf(err) != "session_done" {
		t.Fatalf("call after done: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "sessions", id+".json")); err != nil || strings.Contains(string(data), session.Token) {
		t.Fatalf("an ended session kept its token: %v", err)
	}
	if reserved, err := List(); err != nil || len(reserved) != 0 {
		t.Fatalf("list after done: %+v, %v", reserved, err)
	}
}

func TestSessionExpires(t *testing.T) {
	useFixture(t, "400ms")
	id, device, err := Use("android:emulator-5554", "idle", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, lockpath, err := paths(device)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if held, err := lockHeld(lockpath); err == nil && !held {
			break
		}
		if time.Now().After(deadline) {
			Done(id)
			t.Fatal("idle session kept the device")
		}
	}
	if _, err := Call(id, protocol.Request{Op: "back"}); codeOf(err) != "session_expired" {
		t.Fatalf("call after expiry: %v", err)
	}
}

func TestUnknownSession(t *testing.T) {
	useFixture(t, "1m")
	for _, id := range []string{"abcd2345", "../../etc"} {
		if _, err := Call(id, protocol.Request{Op: "see"}); codeOf(err) != "unknown_session" {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestInFlightCallIsNeverIdle(t *testing.T) {
	r := &runner{view: Status{Op: opReady, Acted: time.Now().Add(-time.Hour)}, idle: 50 * time.Millisecond, release: make(chan struct{})}
	r.token = "test"
	if !r.startOperation("open", "Bearer test") {
		t.Fatal("call was not admitted")
	}
	go r.expireWhenIdle()
	select {
	case <-r.release:
		t.Fatal("session expired during a call")
	case <-time.After(300 * time.Millisecond):
	}
	r.finishOperation()
	select {
	case <-r.release:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not expire after the call finished")
	}
}

func TestPickDevice(t *testing.T) {
	simulators, err := parseSimulators([]byte(`{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-27-3":[{"udid":"B","name":"two","state":"Booted"},{"udid":"A","name":"one","state":"Booted"}],"com.apple.CoreSimulator.SimRuntime.watchOS-27-0":[{"udid":"C","state":"Booted"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = pickDevice(simulators, "booted iOS simulator")
	if codeOf(err) != "several_devices" || !strings.Contains(err.Error(), "ios:A") || strings.Contains(err.Error(), "ios:C") {
		t.Fatalf("got %v", err)
	}
	if _, err := pickDevice(nil, "emulator"); codeOf(err) != "no_device" {
		t.Fatalf("got %v", err)
	}
}
