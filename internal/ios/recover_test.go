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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// slowRunner is a runner on the other end of a backend's connection. Like the real one it does one
// command at a time, so everything after a stuck one waits too.
type slowRunner struct {
	backend *iosBackend
	conn    net.Conn
	// stuckOn is the op that gets no answer until free is closed.
	stuckOn string
	free    chan struct{}
	reply   map[string]any

	mu  sync.Mutex
	got []string
}

func (r *slowRunner) ops() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

func (r *slowRunner) serve() {
	lines := bufio.NewReader(r.conn)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return
		}
		var command struct {
			ID  int    `json:"id"`
			Op  string `json:"op"`
			App string `json:"app"`
		}
		json.Unmarshal(line, &command)
		r.mu.Lock()
		r.got = append(r.got, strings.TrimSpace(command.Op+" "+command.App))
		r.mu.Unlock()
		reply := map[string]any{"foreground": true, "elements": []protocol.Element{
			{Role: "button", Label: "Save", X: 10, Y: 10, Width: 100, Height: 40, Blocks: true},
		}}
		if command.Op == r.stuckOn {
			<-r.free
			for key, value := range r.reply {
				reply[key] = value
			}
		}
		reply["id"] = command.ID
		if json.NewEncoder(r.conn).Encode(reply) != nil {
			return
		}
	}
}

// connect gives the backend a new runner and a process that stands in for xcodebuild.
func connect(t *testing.T, backend *iosBackend, stuckOn string) *slowRunner {
	t.Helper()
	backend.dir = filepath.Join(backend.reservation, "session-"+stuckOn)
	if err := os.MkdirAll(backend.dir, 0700); err != nil {
		t.Fatal(err)
	}
	xcodebuild := exec.Command("/bin/sleep", "60")
	if err := xcodebuild.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	backend.stopped, backend.stopHeartbeat = stopped, make(chan struct{})
	backend.kill = func() { xcodebuild.Process.Kill() }
	go func() {
		backend.exitErr = xcodebuild.Wait()
		close(stopped)
	}()
	ours, theirs := net.Pipe()
	backend.serve(ours)
	runner := &slowRunner{backend: backend, conn: theirs, stuckOn: stuckOn, free: make(chan struct{})}
	go runner.serve()
	t.Cleanup(func() {
		theirs.Close()
		xcodebuild.Process.Kill()
		<-stopped
	})
	return runner
}

// stuckBackend is a backend with an app open and a runner that is stuck on an op. Its second runner,
// which launch starts, answers everything and comes through the channel.
func stuckBackend(t *testing.T, stuckOn string) (*iosBackend, *slowRunner, <-chan *slowRunner) {
	t.Helper()
	lock, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	backend := &iosBackend{device: "SIM", lock: lock, reservation: lock.Name() + ".ios", app: "com.example.app"}
	next := make(chan *slowRunner, 4)
	backend.launch = func(time.Duration) error {
		next <- connect(t, backend, "")
		return nil
	}
	return backend, connect(t, backend, stuckOn), next
}

func shortWait(t *testing.T, wait time.Duration) {
	before := lateWait
	lateWait = wait
	t.Cleanup(func() { lateWait = before })
}

// timeOut sends an op that gets no answer in time.
func timeOut(t *testing.T, backend *iosBackend, command protocol.Command) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_, err := backend.Call(ctx, command)
	if !errors.Is(err, errNoAnswer) || errors.Is(err, protocol.ErrNotSent) || errors.Is(err, protocol.ErrBackendStopped) {
		t.Fatalf("got %v", err)
	}
}

func TestALateAnswerGivesTheSessionBack(t *testing.T) {
	for _, test := range []struct {
		name, want string
		reply      map[string]any
	}{
		{"sent", "The earlier tap answered late: it was sent.", nil},
		{"not sent", "nothing was sent, because the element is outside the app", map[string]any{"error": "the element is outside the app", "not_sent": true}},
		{"error", "answered late, with an error: no luck", map[string]any{"error": "no luck"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, runner, next := stuckBackend(t, "tap")
			runner.reply = test.reply
			timeOut(t, backend, protocol.Command{Op: "tap"})
			time.AfterFunc(100*time.Millisecond, func() { close(runner.free) })
			executor := &protocol.Executor{Backend: backend}
			screen := executor.Execute(context.Background(), protocol.Request{Op: "see"})
			if screen.Failure != nil || len(screen.Elements) != 1 || !strings.Contains(screen.Note, test.want) {
				t.Fatalf("%+v", screen)
			}
			if got := runner.ops(); !slices.Equal(got, []string{"tap", "snapshot"}) || len(next) != 0 {
				t.Fatalf("the runner got %q, and %d were started", got, len(next))
			}
			if again := executor.Execute(context.Background(), protocol.Request{Op: "see"}); again.Failure != nil || again.Note != "" {
				t.Fatalf("%+v", again)
			}
		})
	}
}

func TestNothingIsSentWhileAnActionMayStillLand(t *testing.T) {
	backend, runner, _ := stuckBackend(t, "tap")
	timeOut(t, backend, protocol.Command{Op: "tap"})
	for _, op := range []string{"tap", "back", "fill", "hide-keyboard"} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if _, err := backend.Call(ctx, protocol.Command{Op: op}); !errors.Is(err, protocol.ErrNotSent) {
			t.Errorf("%s: %v", op, err)
		}
		cancel()
	}
	if got := runner.ops(); !slices.Equal(got, []string{"tap"}) {
		t.Fatalf("the runner got %q", got)
	}
}

func TestARunnerThatNeverAnswersIsReplaced(t *testing.T) {
	calls := fakeSimctl(t, "exit 0")
	shortWait(t, 100*time.Millisecond)
	backend, stuck, next := stuckBackend(t, "tap")
	backend.recordPath = "video.mp4"
	stopped := backend.Stopped()
	timeOut(t, backend, protocol.Command{Op: "tap"})
	start := time.Now()
	executor := &protocol.Executor{Backend: backend}
	screen := executor.Execute(context.Background(), protocol.Request{Op: "see"})
	if screen.Failure != nil || len(screen.Elements) != 1 || !strings.Contains(screen.Note, "started again") || !strings.Contains(screen.Note, "earlier tap was sent is not known") {
		t.Fatalf("%+v", screen)
	}
	if took := time.Since(start); took < actionLength {
		t.Errorf("the next command came %s after the runner ended, when a touch could still land", took)
	}
	<-stopped
	if got := stuck.ops(); !slices.Equal(got, []string{"tap"}) {
		t.Fatalf("the stuck runner got %q", got)
	}
	if got := (<-next).ops(); !slices.Equal(got, []string{"attach com.example.app", "snapshot"}) {
		t.Fatalf("the new runner got %q", got)
	}
	if !strings.Contains(calls(), "uninstall SIM "+iosRunnerBundle) || strings.Contains(calls(), "terminate") || strings.Contains(calls(), "launch") {
		t.Fatalf("simctl calls:\n%s", calls())
	}
	if backend.recordPath != "video.mp4" || backend.app != "com.example.app" {
		t.Fatalf("the session lost its state: %q, %q", backend.recordPath, backend.app)
	}
}

func TestTheConnectionClosesWhileAnAnswerIsOwed(t *testing.T) {
	fakeSimctl(t, "exit 0")
	backend, stuck, next := stuckBackend(t, "tap")
	timeOut(t, backend, protocol.Command{Op: "tap"})
	stuck.conn.Close()
	start := time.Now()
	if note, err := backend.Recover(context.Background(), "see"); err != nil || !strings.Contains(note, "started again") || len(next) != 1 {
		t.Fatalf("%q, %v", note, err)
	}
	if took := time.Since(start); took > lateWait/2 {
		t.Fatalf("a closed connection was waited for: %s", took)
	}
}

func TestARestartThatFails(t *testing.T) {
	fakeSimctl(t, "exit 0")
	shortWait(t, 50*time.Millisecond)
	backend, _, _ := stuckBackend(t, "tap")
	starts := 0
	backend.launch = func(time.Duration) error { starts++; return errors.New("no luck") }
	timeOut(t, backend, protocol.Command{Op: "tap"})
	executor := &protocol.Executor{Backend: backend}
	for range 2 {
		failed := executor.Execute(context.Background(), protocol.Request{Op: "see"}).Failure
		if failed == nil || failed.Code != "backend_stopped" || !strings.Contains(failed.Message, "done and reserve again") {
			t.Fatalf("%+v", failed)
		}
	}
	if err := backend.Park(context.Background()); err == nil {
		t.Fatal("parked without a runner")
	}
	if err := backend.Close(); err != nil || starts != 1 {
		t.Fatalf("%v after %d starts", err, starts)
	}
	if _, err := os.Stat(backend.reservation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the reservation is still there: %v", err)
	}
}

func TestARunnerThatCanNotBeRemovedKeepsTheDevice(t *testing.T) {
	fakeSimctl(t, "exit 1")
	shortWait(t, 50*time.Millisecond)
	backend, _, next := stuckBackend(t, "tap")
	timeOut(t, backend, protocol.Command{Op: "tap"})
	if _, err := backend.Recover(context.Background(), "see"); !errors.Is(err, protocol.ErrBackendStopped) || len(next) != 0 {
		t.Fatalf("%v, %d started", err, len(next))
	}
	if err := backend.close(); err == nil {
		t.Fatal("the device was given up with the old runner still installed")
	}
	fakeSimctl(t, "exit 0")
	if err := backend.close(); err != nil {
		t.Fatal(err)
	}
}

func TestDoneWhileStuckIsQuick(t *testing.T) {
	calls := fakeSimctl(t, "exit 0")
	backend, _, _ := stuckBackend(t, "tap")
	timeOut(t, backend, protocol.Command{Op: "tap"})
	start := time.Now()
	if err := backend.Park(context.Background()); err == nil {
		t.Fatal("parked a stuck runner")
	}
	if err := backend.Close(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > parkLateWait+actionLength+2*time.Second {
		t.Fatalf("done took %s", took)
	}
	select {
	case <-backend.stopped:
	default:
		t.Fatal("Close returned while xcodebuild was running")
	}
	if !strings.Contains(calls(), "uninstall") {
		t.Fatal("the runner is still installed")
	}
}

func TestDoneAfterALateAnswerParks(t *testing.T) {
	fakeSimctl(t, "exit 0")
	backend, runner, _ := stuckBackend(t, "tap")
	timeOut(t, backend, protocol.Command{Op: "tap"})
	close(runner.free)
	if err := backend.Park(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := runner.ops(); !slices.Equal(got, []string{"tap", "reset"}) {
		t.Fatalf("the runner got %q", got)
	}
}

func TestAReadThatIsStuckRestartsOnlyOnce(t *testing.T) {
	fakeSimctl(t, "exit 0")
	shortWait(t, 50*time.Millisecond)
	backend, _, _ := stuckBackend(t, "snapshot")
	starts := 0
	backend.launch = func(time.Duration) error { starts++; connect(t, backend, "snapshot"); return nil }
	timeOut(t, backend, protocol.Command{Op: "snapshot"})
	if note, err := backend.Recover(context.Background(), "see"); err != nil || !strings.Contains(note, "started again") || strings.Contains(note, "not known") {
		t.Fatalf("%q, %v", note, err)
	}
	timeOut(t, backend, protocol.Command{Op: "snapshot"})
	if _, err := backend.Recover(context.Background(), "see"); err == nil || !strings.Contains(err.Error(), "relaunch") || errors.Is(err, protocol.ErrBackendStopped) || starts != 1 {
		t.Fatalf("%v after %d starts", err, starts)
	}
	// Ending the app is what helps then, so it isn't held up.
	if _, err := backend.Recover(context.Background(), "relaunch"); err != nil {
		t.Fatal(err)
	}
}

func TestALateOpenOrHomeCounts(t *testing.T) {
	for op, want := range map[string]struct {
		app  string
		home bool
	}{"open": {"com.example.other", false}, "home": {"com.example.app", true}} {
		fakeSimctl(t, "exit 0")
		backend, runner, _ := stuckBackend(t, op)
		timeOut(t, backend, protocol.Command{Op: op, App: "com.example.other"})
		close(runner.free)
		if _, err := backend.Recover(context.Background(), "see"); err != nil || backend.app != want.app || backend.home != want.home {
			t.Errorf("%s: %v, app %q, home %v", op, err, backend.app, backend.home)
		}
	}
}

func TestARestartGoesBackToWhatWasRead(t *testing.T) {
	shortWait(t, 20*time.Millisecond)
	for _, test := range []struct {
		op, app string
		home    bool
		want    []string
	}{
		{"open", "com.example.app", false, []string{"attach com.example.other"}},
		{"home", "", false, []string{"attach com.apple.springboard"}},
		// The app is still in front, so the press did nothing.
		{"home", "com.example.app", false, []string{"attach com.example.app"}},
		{"tap", "com.example.app", true, []string{"attach com.apple.springboard"}},
		{"back", "", false, nil},
	} {
		fakeSimctl(t, "exit 0")
		backend, _, next := stuckBackend(t, test.op)
		backend.app = test.app
		if test.home {
			backend.screen = []protocol.Element{{Role: "system-dialog", Label: "Allow?"}}
			backend.home = true
		}
		timeOut(t, backend, protocol.Command{Op: test.op, App: "com.example.other"})
		if _, err := backend.Recover(context.Background(), "see"); err != nil {
			t.Fatal(err)
		}
		if got := (<-next).ops(); !slices.Equal(got, test.want) {
			t.Errorf("%s with %q open: the new runner got %q", test.op, test.app, got)
		}
	}
}

func TestAKeyboardHiddenByAStuckRunnerComesBack(t *testing.T) {
	fakeSimctl(t, "exit 0")
	shortWait(t, 20*time.Millisecond)
	backend, _, next := stuckBackend(t, "tap")
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "hide-keyboard"}); err != nil {
		t.Fatal(err)
	}
	timeOut(t, backend, protocol.Command{Op: "tap"})
	if _, err := backend.Recover(context.Background(), "see"); err != nil {
		t.Fatal(err)
	}
	if got := (<-next).ops(); !slices.Equal(got, []string{"show-keyboard", "attach com.example.app"}) {
		t.Fatalf("the new runner got %q", got)
	}
	if _, err := os.Stat(backend.keyboardMark()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the mark is still there: %v", err)
	}
}

func TestAnUnansweredTapStopsAFlow(t *testing.T) {
	backend, runner, _ := stuckBackend(t, "tap")
	executor := &protocol.Executor{Backend: slowTaps{backend}}
	step := protocol.FlowStep{Request: protocol.Request{Op: "tap", Label: "Save"}}
	flow := []protocol.FlowStep{step, step}
	response := executor.Execute(context.Background(), protocol.Request{Op: "run", Steps: flow})
	if response.Failure == nil || response.Failure.Code != "outcome_unknown" {
		t.Fatalf("%+v", response.Failure)
	}
	taps := 0
	for _, op := range runner.ops() {
		if op == "tap" {
			taps++
		}
	}
	if taps != 1 {
		t.Fatalf("the runner got %q", runner.ops())
	}
}

// The runner answers with an error, and without not_sent, when it sent a touch and doesn't know how it ended.
func TestATapWithAnErrorIsNotSentAgain(t *testing.T) {
	backend, runner, _ := stuckBackend(t, "tap")
	runner.reply = map[string]any{"error": "the simulator did not confirm the tap"}
	close(runner.free)
	executor := &protocol.Executor{Backend: backend}
	step := protocol.FlowStep{Request: protocol.Request{Op: "tap", Label: "Save"}}
	response := executor.Execute(context.Background(), protocol.Request{Op: "run", Steps: []protocol.FlowStep{step, step}})
	if response.Failure == nil || response.Failure.Code != "outcome_unknown" {
		t.Fatalf("%+v", response.Failure)
	}
	if taps := slices.DeleteFunc(runner.ops(), func(op string) bool { return op != "tap" }); len(taps) != 1 {
		t.Fatalf("the runner got %q", runner.ops())
	}
}

// slowTaps gives a tap less time than the executor does.
type slowTaps struct{ *iosBackend }

func (b slowTaps) Call(ctx context.Context, command protocol.Command) (protocol.Result, error) {
	if command.Op == "tap" {
		short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		ctx = short
	}
	return b.iosBackend.Call(ctx, command)
}

// The longest recovery has to fit into protocol.RecoverLimit, and a see after it into the caller's wait.
func TestARecoveryFitsIntoOneCall(t *testing.T) {
	ending := max(2*iosStopTimeout, longestLanding)
	if longest := lateWait + ending + leastReady + 2*askTimeout; longest > protocol.RecoverLimit {
		t.Fatalf("a recovery can take %s, more than %s", longest, protocol.RecoverLimit)
	}
	shortWait(t, 20*time.Millisecond)
	fakeSimctl(t, "exit 0")
	backend, _, next := stuckBackend(t, "tap")
	replace := backend.launch
	given := time.Duration(0)
	backend.launch = func(ready time.Duration) error { given = ready; return replace(ready) }
	timeOut(t, backend, protocol.Command{Op: "tap"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := backend.Recover(ctx, "see"); err != nil || len(next) != 1 {
		t.Fatal(err)
	}
	if given <= 0 || given > 30*time.Second-2*askTimeout {
		t.Fatalf("the new runner was given %s of a 30 s limit", given)
	}
}
