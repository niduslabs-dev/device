package session

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/trail"
)

const (
	testWaitedIdle = 800 * time.Millisecond
	testGrace      = testWaitedIdle / graceShare
)

func yieldFixture(t *testing.T) string {
	t.Helper()
	dir := queueFixture(t)
	t.Setenv("NIDUS_DEVICE_TEST_WAITED_IDLE", testWaitedIdle.String())
	return dir
}

func keepDeviceFor(t *testing.T, device, name string) string {
	t.Helper()
	id, _, err := useResolved(device, name, maxKeep)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Done(id) })
	return id
}

// queueUp takes a place in the device's queue from this process.
func queueUp(t *testing.T, device, name string) *ticket {
	t.Helper()
	own, err := joinQueue(device, name, lockOf(t, device))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(own.leave)
	return own
}

// idleRunner is a runner in this process whose session last acted this long ago. Its expiry runs
// until the test ends.
func idleRunner(t *testing.T, ago time.Duration, call func(context.Context, protocol.Command) (protocol.Result, error)) *runner {
	t.Helper()
	return &runner{
		view: Status{Device: queueDevice, Op: opReady, Acted: time.Now().Round(0).Add(-ago)}, token: "test",
		idle: maxKeep, waitedIdle: testWaitedIdle, lockpath: lockOf(t, queueDevice), release: make(chan struct{}),
		executor: protocol.Executor{Backend: fakeBackend{call: call}},
	}
}

func (r *runner) watch(t *testing.T) {
	t.Helper()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		r.expireWhenIdle()
	}()
	t.Cleanup(func() {
		r.beginRelease(endedStopped)
		<-stopped
	})
}

func (r *runner) post(body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "/call", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test")
	response := httptest.NewRecorder()
	r.call(response, request)
	return response
}

func (r *runner) staysFor(t *testing.T, limit time.Duration, why string) {
	t.Helper()
	select {
	case <-r.release:
		t.Fatal("the session ended: " + why)
	case <-time.After(limit):
	}
}

func (r *runner) ends(t *testing.T) {
	t.Helper()
	select {
	case <-r.release:
	case <-time.After(patience):
		t.Fatal("the session kept the device")
	}
}

func TestAnIdleSessionGoesToTheWaitersInTurn(t *testing.T) {
	dir := yieldFixture(t)
	t.Setenv(fixtureTrail, "1")
	holder := keepDeviceFor(t, queueDevice, "holder")
	first := startWaiter(t, "android", "first", "1m")
	awaitQueue(t, "first")
	second := startWaiter(t, "android", "second", "1m")

	next := first.reserved(t)
	_, err := Call(holder, protocol.Request{Op: "see"})
	if codeOf(err) != "session_expired" {
		t.Fatalf("call after it was freed: %v", err)
	}
	want := "Session " + holder + " had no call for 800ms while someone was waiting for the device, so it was freed for them. Nothing was sent. To queue for it again: device use android:emulator-5554 --as <name> --wait 10m"
	if err.Error() != want {
		t.Fatalf("got  %s\nwant %s", err, want)
	}
	if _, err := Done(holder); codeOf(err) != "session_expired" {
		t.Fatalf("done after it was freed: %v", err)
	}
	last := second.reserved(t)
	if _, err := Call(next, protocol.Request{Op: "see"}); codeOf(err) != "session_expired" {
		t.Fatalf("the first waiter's own idle session: %v", err)
	}
	// Nobody waits any more.
	time.Sleep(2 * testWaitedIdle)
	if response, err := Call(last, protocol.Request{Op: "see"}); err != nil || response.Failure != nil {
		t.Fatalf("%+v, %v", response, err)
	}
	release(t, last)
	noTickets(t, dir)

	ended := map[string]int{}
	for _, record := range saved(t, trail.Dir(dir), 3) {
		ended[record.Ended]++
	}
	if ended[endedFreed] != 2 || ended[endedDone] != 1 {
		t.Fatalf("the trails ended with %v", ended)
	}
}

func TestCallsKeepASessionThatIsWaitedFor(t *testing.T) {
	yieldFixture(t)
	const waited = 2 * time.Second
	t.Setenv("NIDUS_DEVICE_TEST_WAITED_IDLE", waited.String())
	id := keepDeviceFor(t, queueDevice, "holder")
	queueUp(t, queueDevice, "waiter")
	for start := time.Now(); time.Since(start) < 2*waited; time.Sleep(waited / 8) {
		if response, err := Call(id, protocol.Request{Op: "see"}); err != nil || response.Failure != nil {
			t.Fatalf("%+v, %v", response, err)
		}
	}
	awaitFree(t, lockOf(t, queueDevice))
}

func TestACallIsNotCutOffForAWaiter(t *testing.T) {
	yieldFixture(t)
	started, finish := make(chan struct{}), make(chan struct{})
	r := idleRunner(t, 0, func(context.Context, protocol.Command) (protocol.Result, error) {
		close(started)
		<-finish
		return fakeSnapshot("Open"), nil
	})
	r.watch(t)
	queueUp(t, queueDevice, "waiter")
	answered := make(chan int, 1)
	go func() { answered <- r.post(`{"op":"see"}`).Code }()
	<-started
	r.viewMu.Lock()
	// As after a sleep in the middle of the call.
	r.view.Acted = r.view.Acted.Add(-time.Hour)
	r.viewMu.Unlock()
	r.staysFor(t, 2*testWaitedIdle, "during a call")
	finished := time.Now()
	close(finish)
	if code := <-answered; code != http.StatusOK {
		t.Fatalf("the call returned %d", code)
	}
	r.ends(t)
	if kept := time.Since(finished); kept < testWaitedIdle {
		t.Fatalf("ended %s after the call, which counts until its end", kept)
	}
}

func TestALongIdleSessionGetsAGrace(t *testing.T) {
	yieldFixture(t)
	r := idleRunner(t, 30*time.Minute, nil)
	r.watch(t)
	r.staysFor(t, testWaitedIdle, "nobody waits")
	joined := time.Now()
	queueUp(t, queueDevice, "waiter")
	r.ends(t)
	if kept := time.Since(joined); kept < testGrace {
		t.Fatalf("ended %s after the waiter came", kept)
	}
}

func TestAWaiterThatDiesInTheGraceFreesNothing(t *testing.T) {
	yieldFixture(t)
	r := idleRunner(t, 30*time.Minute, nil)
	r.waitedIdle = 4 * time.Second
	r.watch(t)
	dead := queueUp(t, queueDevice, "dead")
	for deadline := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		r.viewMu.Lock()
		seen := !r.queue.since.IsZero()
		r.viewMu.Unlock()
		if seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the waiter was not seen")
		}
	}
	// Its file stays, unlocked, like a killed process leaves it.
	dead.file.Close()
	r.staysFor(t, 2*time.Second, "its waiter was dead")
	joined := time.Now()
	queueUp(t, queueDevice, "next")
	r.ends(t)
	if kept := time.Since(joined); kept < time.Second {
		t.Fatalf("the next waiter took over the dead one's grace: %s", kept)
	}
}

func TestACallAtTheMomentOfTheExpiry(t *testing.T) {
	yieldFixture(t)
	t.Setenv("NIDUS_DEVICE_TEST_WAITED_IDLE", "200ms")
	t.Setenv(fixtureTrail, "1")
	queueUp(t, queueDevice, "waiter")
	answered, refused := 0, 0
	for attempt := range 12 {
		id, _, err := start(context.Background(), queueDevice, "holder", maxKeep)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(185+4*attempt) * time.Millisecond)
		var calls sync.WaitGroup
		outcomes := make(chan error, 4)
		for range cap(outcomes) {
			calls.Add(1)
			go func() {
				defer calls.Done()
				_, err := Call(id, protocol.Request{Op: "see"})
				outcomes <- err
			}()
		}
		calls.Wait()
		close(outcomes)
		for err := range outcomes {
			switch {
			case err == nil:
				answered++
			case codeOf(err) == "session_expired" && strings.Contains(err.Error(), "Nothing was sent. To queue"):
				refused++
			default:
				t.Fatalf("attempt %d: %s: %v", attempt, codeOf(err), err)
			}
		}
		awaitFree(t, lockOf(t, queueDevice))
	}
	t.Logf("%d calls were answered and %d refused", answered, refused)
}

func TestTheQueueWatch(t *testing.T) {
	start := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	const grace = 30 * time.Second
	type step struct {
		at     time.Duration
		waited bool
		want   bool
	}
	for name, steps := range map[string][]step{
		"a full grace":            {{0, true, false}, {9 * time.Second, true, false}, {18 * time.Second, true, false}, {27 * time.Second, true, false}, {30 * time.Second, true, true}},
		"the waiter left":         {{0, true, false}, {9 * time.Second, true, false}, {18 * time.Second, false, false}, {27 * time.Second, true, false}, {36 * time.Second, true, false}},
		"the computer slept":      {{0, true, false}, {9 * time.Second, true, false}, {8 * time.Hour, true, false}, {8*time.Hour + 9*time.Second, true, false}},
		"the clock was set back":  {{0, true, false}, {-time.Hour, true, false}, {-time.Hour + 9*time.Second, true, false}},
		"asleep with no waiter":   {{0, false, false}, {8 * time.Hour, true, false}},
		"waiting after the sleep": {{0, true, false}, {time.Hour, true, false}, {time.Hour + 10*time.Second, true, false}, {time.Hour + 20*time.Second, true, false}, {time.Hour + 30*time.Second, true, true}},
	} {
		var q queueWatch
		for _, s := range steps {
			if got := q.look(at(s.at), s.waited, grace); got != s.want {
				t.Errorf("%s: after %s got %v", name, s.at, got)
			}
		}
	}
}

func TestSleepIsNotActivity(t *testing.T) {
	now := time.Now().Round(0)
	r := &runner{view: Status{Op: opReady, Acted: now.Add(-8 * time.Hour)}}
	if !r.inactiveFor(now, defaultWaitedIdle) {
		t.Fatal("a session that slept counts as active")
	}
	r.view.Busy = true
	if r.inactiveFor(now, defaultWaitedIdle) {
		t.Fatal("a call that slept counts as idle")
	}
}

func TestARecordingIsActivityForAWhile(t *testing.T) {
	yieldFixture(t)
	r := idleRunner(t, 0, func(context.Context, protocol.Command) (protocol.Result, error) { return protocol.Result{}, nil })
	r.watch(t)
	queueUp(t, queueDevice, "waiter")
	if response := r.post(`{"op":"record-start","path":"/tmp/a.mp4"}`); response.Code != http.StatusOK {
		t.Fatalf("record start: %s", response.Body)
	}
	r.staysFor(t, 2*testWaitedIdle, "while recording")

	r.viewMu.Lock()
	now := r.recording.Add(recordingActivity + time.Minute)
	if got := now.Sub(r.lastActive(now)); got != time.Minute {
		t.Errorf("a forgotten recording was active %s ago", got)
	}
	r.viewMu.Unlock()

	stopped := time.Now()
	if response := r.post(`{"op":"record-stop"}`); response.Code != http.StatusOK && response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("record stop: %s", response.Body)
	}
	r.ends(t)
	if kept := time.Since(stopped); kept < testWaitedIdle {
		t.Fatalf("ended %s after the recording", kept)
	}
}

func TestAFailedRecordingIsNoActivity(t *testing.T) {
	r := &runner{}
	r.noteRecording("record-start", true)
	if !r.recording.IsZero() {
		t.Fatal("a recording that didn't start counts")
	}
}

func TestAWarmRunnerStartsEachSessionFresh(t *testing.T) {
	dir := warmFixture(t, "1m")
	t.Setenv("NIDUS_DEVICE_TEST_WAITED_IDLE", testWaitedIdle.String())
	os.Remove(filepath.Join(dir, "starts"))
	id, _, err := useDevice("first")
	if err != nil {
		t.Fatal(err)
	}
	if response, err := Call(id, protocol.Request{Op: "record-start", Path: filepath.Join(dir, "a.mp4")}); err != nil || response.Failure != nil {
		t.Fatalf("record start: %+v, %v", response, err)
	}
	release(t, id)

	// The recording of the first session doesn't hold the second one's place.
	if id, _, err = useResolved(warmDevice, "second", maxKeep); err != nil {
		t.Fatal(err)
	}
	if starts(t, dir) != 1 {
		t.Fatal("the runner was not taken over")
	}
	if view := onlyReserved(t); view.KeepWaited != "800ms" {
		t.Fatalf("status %+v", view)
	}
	queueUp(t, warmDevice, "waiter")
	awaitFree(t, lockOf(t, warmDevice))
	if _, err := Call(id, protocol.Request{Op: "see"}); codeOf(err) != "session_expired" || !strings.Contains(err.Error(), "device use "+warmDevice+" --as <name> --wait 10m") {
		t.Fatalf("call after it was freed: %v", err)
	}
}

func TestOtherVersionsAndTheQueue(t *testing.T) {
	yieldFixture(t)
	const waited = 2 * time.Second
	t.Setenv("NIDUS_DEVICE_TEST_WAITED_IDLE", waited.String())
	id := holdDevice(t, queueDevice, "holder")
	if notice := WaitingNotice(id); notice != "" {
		t.Fatalf("nobody waits: %s", notice)
	}
	// A ticket as 0.13.0 writes it.
	path := lockOf(t, queueDevice) + ticketMark + "00000001-abcd2345"
	old, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	old.WriteString(`{"device":"android:emulator-5554","owner":"old"}`)
	if err := flock(old); err != nil {
		t.Fatal(err)
	}
	if want := "1 waiting for this device. With no call for 2s it goes to them."; WaitingNotice(id) != want {
		t.Fatalf("notice: %q", WaitingNotice(id))
	}
	awaitFree(t, lockOf(t, queueDevice))
	if notice := WaitingNotice(id); notice != "" {
		t.Fatalf("the session has ended: %s", notice)
	}

	// What an older command reads of the ended session.
	recordFile, err := recordPath(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(recordFile)
	if err != nil {
		t.Fatal(err)
	}
	var ended struct {
		Ended string
		Idle  time.Duration
	}
	if err := json.Unmarshal(data, &ended); err != nil || ended.Ended != endedExpired || ended.Idle != waited {
		t.Fatalf("record %s, %v", data, err)
	}

	// The runner of an older version holds on, so nothing is promised.
	if err := os.WriteFile(recordFile, []byte(`{"device":"android:emulator-5554","token":"t","version":"0.18.2","idle":600000000000}`), 0600); err != nil {
		t.Fatal(err)
	}
	if notice := WaitingNotice(id); notice != "" {
		t.Fatalf("notice for an older runner: %s", notice)
	}
	view := Status{Device: queueDevice, Owner: "old", Op: opReady, Reserved: true, Waiting: []string{"next"}}
	if line := view.Describe(time.Now()); !strings.HasSuffix(line, `Waiting: "next"`) {
		t.Fatalf("listing of an older runner: %s", line)
	}
}

func TestTheRealCommandTellsTheHolder(t *testing.T) {
	yieldFixture(t)
	t.Setenv("NIDUS_DEVICE_TEST_WAITED_IDLE", "20s")
	binary := filepath.Join(t.TempDir(), "device")
	if output, err := exec.Command("go", "build", "-o", binary, "../../cmd/device").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	run := func(args ...string) (stdout, stderr string) {
		w := &waiterProcess{command: exec.Command(binary, args...)}
		w.command.Stdout = &w.stdout
		w.run(t)
		w.end(t, 0)
		return w.stdout.String(), w.stderr.String()
	}
	id := keepDeviceFor(t, queueDevice, "holder")
	if _, stderr := run(id, "see"); stderr != "" {
		t.Fatalf("nobody waits: %s", stderr)
	}
	queueUp(t, queueDevice, "a")
	queueUp(t, queueDevice, "b")
	const notice = "2 waiting for this device. With no call for 20s it goes to them.\n"
	for _, args := range [][]string{{id, "see"}, {id, "see", "--json"}} {
		stdout, stderr := run(args...)
		if stderr != notice || stdout == "" || strings.Contains(stdout, "waiting for") {
			t.Fatalf("%q: stdout %s\nstderr %s", args[1:], stdout, stderr)
		}
		if len(args) == 3 && !json.Valid([]byte(stdout)) {
			t.Fatalf("not JSON: %s", stdout)
		}
	}
	if stdout, _ := run(); !strings.HasSuffix(stdout, "kept for up to 1h with no calls. Waiting: \"a\", \"b\", who get it after 20s with no calls\n") {
		t.Fatalf("listing: %s", stdout)
	}
	if stdout, _ := run("--json"); !strings.Contains(stdout, `"keepWaited":"20s"`) {
		t.Fatalf("listing: %s", stdout)
	}
}

// BenchmarkLookAtTheQueue is what an idle session does once a second, and a call once.
func BenchmarkLookAtTheQueue(b *testing.B) {
	b.Setenv("NIDUS_DEVICE_STATE_DIR", b.TempDir())
	_, lockpath, err := paths(queueDevice)
	if err != nil {
		b.Fatal(err)
	}
	// About as many files as a busy computer's state directory has.
	for index := range 40 {
		if err := os.WriteFile(filepath.Join(filepath.Dir(lockpath), strings.Repeat("x", index+1)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	for _, name := range []string{"a", "b", "c"} {
		own, err := joinQueue(queueDevice, name, lockpath)
		if err != nil {
			b.Fatal(err)
		}
		defer own.leave()
	}
	for b.Loop() {
		if queue, err := liveTickets(lockpath); err != nil || len(queue) != 3 {
			b.Fatal(queue, err)
		}
	}
}
