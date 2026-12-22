package session

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// probeParker is the backend of a fixture runner that can be kept warm. It writes what happens to
// it in the state directory, and stops when a file called stop-backend appears there.
type probeParker struct {
	fakeBackend
	dir     string
	stopped chan struct{}
}

func (p *probeParker) Park(context.Context) error {
	if _, err := os.Stat(filepath.Join(p.dir, "unhealthy")); err == nil {
		os.Remove(filepath.Join(p.dir, "unhealthy"))
		return os.ErrInvalid
	}
	return nil
}

func (p *probeParker) Stopped() <-chan struct{} { return p.stopped }

func openProbeParker(dir string) protocol.Backend {
	os.Remove(filepath.Join(dir, "stop-backend"))
	p := &probeParker{dir: dir, stopped: make(chan struct{})}
	p.call = func(context.Context, protocol.Command) (protocol.Result, error) { return fakeSnapshot("Open"), nil }
	if os.Getenv(fixtureTrail) != "" {
		p.call = newTrailApp().call
	}
	file, _ := os.OpenFile(filepath.Join(dir, "starts"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	file.WriteString("x")
	file.Close()
	go func() {
		for {
			if _, err := os.Stat(filepath.Join(dir, "stop-backend")); err == nil {
				close(p.stopped)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	return p
}

func warmFixture(t *testing.T, warm string) string {
	t.Helper()
	dir := useFixture(t, "1m")
	t.Setenv("NIDUS_DEVICE_TEST_WARM", warm)
	t.Cleanup(func() {
		// Nothing may outlive the test: a warm runner ends when its backend stops.
		os.WriteFile(filepath.Join(dir, "stop-backend"), nil, 0600)
		_, lockpath, _ := paths(warmDevice)
		awaitFree(t, lockpath)
	})
	return dir
}

const warmDevice = "ios:00000000-0000-0000-0000-000000000000"

func awaitFree(t *testing.T, lockpath string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if held, err := lockHeld(lockpath); err == nil && !held {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the runner kept the lock")
		}
	}
}

func starts(t *testing.T, dir string) int {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(dir, "starts"))
	return len(data)
}

func useAndPark(t *testing.T, owner string) string {
	t.Helper()
	id, _, err := useDevice(owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
	return id
}

func useDevice(owner string) (string, string, error) { return useResolved(warmDevice, owner, 0) }

func TestAWarmRunnerIsFreeAndIsTakenOver(t *testing.T) {
	dir := warmFixture(t, "1m")
	first := useAndPark(t, "first")
	if reserved, err := List(); err != nil || len(reserved) != 0 {
		t.Fatalf("a warm device is listed as reserved: %+v, %v", reserved, err)
	}
	_, lockpath, _ := paths(warmDevice)
	if held, err := lockHeld(lockpath); err != nil || !held {
		t.Fatalf("a warm runner must keep the lock: %v, %v", held, err)
	}
	if _, err := Call(first, protocol.Request{Op: "see"}); codeOf(err) != "session_done" {
		t.Fatalf("call with the old id: %v", err)
	}

	second, _, err := useDevice("second")
	if err != nil {
		t.Fatal(err)
	}
	if starts(t, dir) != 1 {
		t.Fatalf("%d backends were started", starts(t, dir))
	}
	old, _ := readRecord(first)
	current, _ := readRecord(second)
	if old.Token != "" || current.Token == "" {
		t.Fatal("the new session must have its own token and the old one none")
	}
	response, err := Call(second, protocol.Request{Op: "see"})
	if err != nil || response.Failure != nil || response.Elements[0].Ref != "e1" {
		t.Fatalf("a taken over session must start with fresh refs: %+v, %v", response, err)
	}
	if reserved, err := List(); err != nil || len(reserved) != 1 || reserved[0].Owner != "second" {
		t.Fatalf("list: %+v, %v", reserved, err)
	}
	if _, err := Done(second); err != nil {
		t.Fatal(err)
	}
}

func TestTwoUsesRaceForAWarmRunner(t *testing.T) {
	dir := warmFixture(t, "1m")
	for round := 0; round < 5; round++ {
		useAndPark(t, "before")
		var wait sync.WaitGroup
		ids, errs := make([]string, 2), make([]error, 2)
		for index := range ids {
			wait.Add(1)
			go func() {
				defer wait.Done()
				ids[index], _, errs[index] = useDevice("racer")
			}()
		}
		wait.Wait()
		won := 0
		if errs[0] != nil {
			won = 1
		}
		if errs[won] != nil || codeOf(errs[1-won]) != "busy" {
			t.Fatalf("round %d: %v and %v", round, errs[0], errs[1])
		}
		if response, err := Call(ids[won], protocol.Request{Op: "see"}); err != nil || response.Failure != nil {
			t.Fatalf("round %d: the winner can't act: %+v, %v", round, response, err)
		}
		if _, err := Done(ids[won]); err != nil {
			t.Fatal(err)
		}
	}
	if starts(t, dir) != 1 {
		t.Fatalf("%d backends were started", starts(t, dir))
	}
}

func TestAWarmRunnerExpires(t *testing.T) {
	warmFixture(t, "400ms")
	useAndPark(t, "first")
	_, lockpath, _ := paths(warmDevice)
	awaitFree(t, lockpath)
	if _, err := os.Stat(ownerPath(lockpath)); !os.IsNotExist(err) {
		t.Fatalf("an owner record was left behind: %v", err)
	}
}

func TestAWarmRunnerWhoseBackendStopsIsReleased(t *testing.T) {
	dir := warmFixture(t, "1m")
	useAndPark(t, "first")
	os.WriteFile(filepath.Join(dir, "stop-backend"), nil, 0600)
	_, lockpath, _ := paths(warmDevice)
	awaitFree(t, lockpath)
}

func TestAnUnhealthyWarmRunnerIsReplaced(t *testing.T) {
	dir := warmFixture(t, "1m")
	useAndPark(t, "first")
	os.WriteFile(filepath.Join(dir, "unhealthy"), nil, 0600)
	id, _, err := useDevice("second")
	if err != nil {
		t.Fatal(err)
	}
	if starts(t, dir) != 2 {
		t.Fatalf("%d backends were started, want a cold start", starts(t, dir))
	}
	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
}

func TestAWarmRunnerFromAnotherBuildIsReplaced(t *testing.T) {
	warmFixture(t, "1m")
	useAndPark(t, "first")
	sock, lockpath, _ := paths(warmDevice)
	body := `{"id":"abcd2345","owner":"newer","token":"t","binary":"another build"}`
	status, _, err := send(sock, "POST", "/adopt", "t", []byte(body), adoptTimeout)
	if err != nil || status != 412 {
		t.Fatalf("adopt from another build: %d, %v", status, err)
	}
	awaitFree(t, lockpath)
}

func TestAKilledWarmRunnerFreesTheDevice(t *testing.T) {
	warmFixture(t, "1m")
	useAndPark(t, "first")
	_, lockpath, _ := paths(warmDevice)
	pid := warmRunnerPID(t, filepath.Dir(lockpath))
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	awaitFree(t, lockpath)
	id, _, err := useDevice("after")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
}

func warmRunnerPID(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "runner-pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}
