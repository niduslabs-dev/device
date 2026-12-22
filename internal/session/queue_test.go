package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	fixtureWaiter    = "NIDUS_DEVICE_TEST_WAITER"
	fixtureSlowStart = "NIDUS_DEVICE_TEST_SLOW_START"
	fixtureAbandon   = "NIDUS_DEVICE_TEST_ABANDON"

	queueDevice = "android:emulator-5554"
	// patience bounds every wait in these tests.
	patience = 20 * time.Second
)

// waitAsProcess is `device use <device> --as <name> --wait <duration>` with the fixture's runner.
func waitAsProcess() int {
	waitPoll, presencePoll = 50*time.Millisecond, 200*time.Millisecond
	if wait, err := time.ParseDuration(os.Getenv(fixtureAbandon)); err == nil {
		abandonWait = wait
	}
	wait, _ := time.ParseDuration(os.Args[3])
	ctx := StopSignals()
	id, _, err := UseWhenFree(ctx, os.Args[1], os.Args[2], 0, wait, func(line string) { fmt.Fprintln(os.Stderr, line) })
	if err == nil {
		err = Deliver(ctx, id, func() error { _, err := fmt.Println(id); return err })
	}
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, err)
	var coded *Error
	if errors.As(err, &coded) && coded.Exit != 0 {
		return coded.Exit
	}
	return 1
}

// queueFixture is useFixture with stand-ins for adb and xcrun that list what the state directory's
// adb and simctl files say.
func queueFixture(t *testing.T) string {
	t.Helper()
	dir := useFixture(t, "1m")
	// The race detector otherwise keeps every process for a second after it has finished.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	bin := t.TempDir()
	for name, file := range map[string]string{"adb": "adb", "xcrun": "simctl"} {
		script := fmt.Sprintf("#!/bin/sh\nexec /bin/cat '%s'\n", filepath.Join(dir, file))
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	setPresent(t, dir, true)
	return dir
}

func setPresent(t *testing.T, dir string, present bool) {
	t.Helper()
	adb, simctl := "List of devices attached\n", `{"devices":{}}`
	if present {
		adb += "emulator-5554\tdevice\n"
		simctl = `{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-27-3":[{"udid":"` + strings.TrimPrefix(warmDevice, "ios:") + `","name":"one","state":"Booted"}]}}`
	}
	if err := errors.Join(writeFileAtomically(filepath.Join(dir, "adb"), []byte(adb)), writeFileAtomically(filepath.Join(dir, "simctl"), []byte(simctl))); err != nil {
		t.Fatal(err)
	}
}

type waiterProcess struct {
	command        *exec.Cmd
	stdout, stderr bytes.Buffer
	exited         chan struct{}
}

func startWaiter(t *testing.T, device, name, wait string, env ...string) *waiterProcess {
	t.Helper()
	w := &waiterProcess{command: exec.Command(os.Args[0], device, name, wait)}
	w.command.Env = append(append(os.Environ(), fixtureWaiter+"=1"), env...)
	w.command.Stdout = &w.stdout
	w.run(t)
	return w
}

func (w *waiterProcess) run(t *testing.T) {
	t.Helper()
	w.exited = make(chan struct{})
	w.command.Stderr = &w.stderr
	if err := w.command.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		w.command.Wait()
		close(w.exited)
	}()
	t.Cleanup(func() {
		w.command.Process.Kill()
		<-w.exited
	})
}

func (w *waiterProcess) running() bool {
	select {
	case <-w.exited:
		return false
	default:
		return true
	}
}

// end waits for the process and checks its exit status.
func (w *waiterProcess) end(t *testing.T, status int) {
	t.Helper()
	select {
	case <-w.exited:
	case <-time.After(patience):
		t.Fatal("the waiter did not end")
	}
	if got := w.command.ProcessState.ExitCode(); got != status {
		t.Fatalf("exit status %d, want %d\nstdout: %s\nstderr: %s", got, status, &w.stdout, &w.stderr)
	}
}

// reserved waits for the process to print an id and returns it.
func (w *waiterProcess) reserved(t *testing.T) string {
	t.Helper()
	w.end(t, 0)
	id := strings.TrimSuffix(w.stdout.String(), "\n")
	if !IsID(id) {
		t.Fatalf("stdout is not just an id: %q", id)
	}
	return id
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			reserved, err := List()
			t.Fatalf("not reached: %s\nlist: %+v, %v", what, reserved, err)
		}
	}
}

func queueNames(t *testing.T) []string {
	t.Helper()
	reserved, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(reserved) == 0 {
		return nil
	}
	return reserved[0].Waiting
}

func awaitQueue(t *testing.T, names ...string) {
	t.Helper()
	eventually(t, fmt.Sprintf("queue %q", names), func() bool { return slices.Equal(queueNames(t), names) })
}

func holdDevice(t *testing.T, device, name string) string {
	t.Helper()
	id, _, err := useResolved(device, name, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Done(id) })
	return id
}

func release(t *testing.T, id string) {
	t.Helper()
	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
}

func noTickets(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, "*"+ticketMark+"*")); len(left) != 0 {
		t.Fatalf("tickets were left behind: %q", left)
	}
}

func deviceFree(t *testing.T) bool {
	t.Helper()
	reserved, err := List()
	return err == nil && len(reserved) == 0
}

// listAllTheTime lists devices without a pause until the test ends, which must not disturb anyone.
func listAllTheTime(t *testing.T) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				List()
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-stopped })
}

func TestWaitersGetTheDeviceInOrder(t *testing.T) {
	dir := queueFixture(t)
	id := holdDevice(t, queueDevice, "holder")
	listAllTheTime(t)
	names := []string{"a", "b", "c"}
	waiters := map[string]*waiterProcess{}
	for index, name := range names {
		waiters[name] = startWaiter(t, "android", name, "1m")
		awaitQueue(t, names[:index+1]...)
	}
	tickets, _ := filepath.Glob(filepath.Join(dir, "*"+ticketMark+"*"))
	for _, path := range tickets {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v, %v", path, info, err)
		}
	}
	for index, name := range names {
		release(t, id)
		id = waiters[name].reserved(t)
		for _, later := range names[index+1:] {
			if !waiters[later].running() {
				t.Fatalf("%s ended while %s holds the device: %s", later, name, &waiters[later].stderr)
			}
		}
		awaitQueue(t, names[index+1:]...)
		if reserved, err := List(); err != nil || len(reserved) != 1 || reserved[0].Owner != name {
			t.Fatalf("list: %+v, %v", reserved, err)
		}
	}
	release(t, id)
	noTickets(t, dir)

	lines := strings.Split(strings.TrimSpace(waiters["c"].stderr.String()), "\n")
	if want := `Waiting for android:emulator-5554, taken by "holder". You are number 3 in line, behind "a", "b".`; lines[0] != want {
		t.Fatalf("first line: %s", lines[0])
	}
	if len(slices.Compact(slices.Clone(lines))) != len(lines) {
		t.Fatalf("a line was repeated: %q", lines)
	}
	if lines := waiters["a"].stderr.String(); lines != "Waiting for android:emulator-5554, taken by \"holder\". You are next.\n" {
		t.Fatalf("the first waiter was told: %s", lines)
	}
}

func TestAKilledWaiterDropsOut(t *testing.T) {
	dir := queueFixture(t)
	id := holdDevice(t, queueDevice, "holder")
	killed := startWaiter(t, "android", "killed", "1m")
	awaitQueue(t, "killed")
	next := startWaiter(t, "android", "next", "1m")
	awaitQueue(t, "killed", "next")
	if err := killed.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	awaitQueue(t, "next")
	release(t, id)
	release(t, next.reserved(t))

	// The file it left is deleted by a later waiter.
	left, _ := filepath.Glob(filepath.Join(dir, "*"+ticketMark+"*"))
	if len(left) != 1 {
		t.Fatalf("tickets: %q", left)
	}
	old := time.Now().Add(-2 * staleTicket)
	if err := os.Chtimes(left[0], old, old); err != nil {
		t.Fatal(err)
	}
	release(t, startWaiter(t, "android", "later", "1m").reserved(t))
	noTickets(t, dir)
}

func TestAWaiterTimesOut(t *testing.T) {
	dir := queueFixture(t)
	id := holdDevice(t, queueDevice, "holder")
	early := startWaiter(t, "android", "early", "700ms")
	awaitQueue(t, "early")
	next := startWaiter(t, "android", "next", "1m")
	early.end(t, 3)
	if early.stdout.Len() != 0 || !strings.Contains(early.stderr.String(), "did not come free within 700ms. Nothing was reserved.") {
		t.Fatalf("stdout %q, stderr %q", &early.stdout, &early.stderr)
	}
	awaitQueue(t, "next")
	release(t, id)
	release(t, next.reserved(t))
	noTickets(t, dir)

	_, _, err := UseWhenFree(context.Background(), "android", "x", 0, 2*time.Hour, nil)
	if codeOf(err) != "usage" {
		t.Fatalf("a wait of 2h: %v", err)
	}
}

func TestASignalStopsAWaiter(t *testing.T) {
	dir := queueFixture(t)
	holdDevice(t, queueDevice, "holder")
	for _, stop := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		w := startWaiter(t, "android", "stopped", "1m")
		awaitQueue(t, "stopped")
		w.command.Process.Signal(stop)
		w.end(t, 128+int(stop))
		if w.stdout.Len() != 0 || !strings.Contains(w.stderr.String(), "Nothing was reserved.") {
			t.Fatalf("stdout %q, stderr %q", &w.stdout, &w.stderr)
		}
		noTickets(t, dir)
	}
}

func TestASignalWhileTheRunnerStarts(t *testing.T) {
	for _, test := range []struct{ name, slow, abandon, says string }{
		{"the runner ends in time", "500ms", "10s", nothingReserved},
		{"the runner takes longer", "1500ms", "100ms", stillStarting},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := queueFixture(t)
			t.Setenv(fixtureSlowStart, test.slow)
			w := startWaiter(t, "android", "stopped", "1m", fixtureAbandon+"="+test.abandon)
			eventually(t, "a runner that is starting", func() bool {
				reserved, _ := List()
				return len(reserved) == 1 && reserved[0].Op == opStarting
			})
			w.command.Process.Signal(syscall.SIGTERM)
			w.end(t, 143)
			if w.stdout.Len() != 0 || !strings.Contains(w.stderr.String(), test.says) {
				t.Fatalf("stdout %q, stderr %q", &w.stdout, &w.stderr)
			}
			if test.says == nothingReserved && !deviceFree(t) {
				t.Fatal("the device is still reserved")
			}
			eventually(t, "a free device", func() bool { return deviceFree(t) })
			noTickets(t, dir)
		})
	}
}

// The signal lands anywhere from before the queue to after the id is printed. Either the id is
// printed and works, or the device is free.
func TestASignalAtAnyMoment(t *testing.T) {
	for _, device := range []string{queueDevice, warmDevice} {
		t.Run(device, func(t *testing.T) {
			dir := queueFixture(t)
			if device == warmDevice {
				t.Setenv("NIDUS_DEVICE_TEST_WARM", "1m")
				t.Cleanup(func() {
					os.WriteFile(filepath.Join(dir, "stop-backend"), nil, 0600)
					_, lockpath, _ := paths(warmDevice)
					awaitFree(t, lockpath)
				})
				release(t, holdDevice(t, device, "before"))
			}
			begun := time.Now()
			release(t, startWaiter(t, device, "timed", "1m").reserved(t))
			step := time.Since(begun) / 12
			for round := range 14 {
				w := startWaiter(t, device, "stopped", "1m")
				time.Sleep(time.Duration(round) * step)
				w.command.Process.Signal(syscall.SIGTERM)
				select {
				case <-w.exited:
				case <-time.After(patience):
					t.Fatal("the waiter did not end")
				}
				if w.command.ProcessState.ExitCode() == 0 {
					release(t, w.reserved(t))
				}
				eventually(t, "a free device", func() bool { return deviceFree(t) })
			}
		})
	}
}

func TestAnIDThatIsNotDeliveredEndsTheSession(t *testing.T) {
	queueFixture(t)
	use := func() string { return holdDevice(t, queueDevice, "undelivered") }
	stopped := func() (context.Context, func()) {
		ctx, cancel := context.WithCancelCause(context.Background())
		return ctx, func() { cancel(&Error{Code: "interrupted", Message: "Stopped.", Exit: 143}) }
	}

	ctx, stop := stopped()
	stop()
	err := Deliver(ctx, use(), func() error { t.Error("the id was printed after the signal"); return nil })
	if codeOf(err) != "interrupted" || err.Error() != "Stopped. Nothing was reserved." || !deviceFree(t) {
		t.Fatalf("signal before the write: %v", err)
	}

	ctx, stop = stopped()
	err = Deliver(ctx, use(), func() error { stop(); return nil })
	if codeOf(err) != "interrupted" || !deviceFree(t) {
		t.Fatalf("signal during the write: %v", err)
	}

	err = Deliver(context.Background(), use(), func() error { return os.ErrClosed })
	if codeOf(err) != "not_delivered" || !deviceFree(t) {
		t.Fatalf("failed write: %v", err)
	}

	id := use()
	if err := Deliver(context.Background(), id, func() error { return nil }); err != nil || deviceFree(t) {
		t.Fatalf("a delivered id: %v", err)
	}
	release(t, id)

	// A real stdout that nobody reads: the write must not kill the process with SIGPIPE.
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	readEnd.Close()
	w := &waiterProcess{command: exec.Command(os.Args[0], "android", "unread", "1m")}
	w.command.Env, w.command.Stdout = append(os.Environ(), fixtureWaiter+"=1"), writeEnd
	w.run(t)
	writeEnd.Close()
	w.end(t, 1)
	if !strings.Contains(w.stderr.String(), "could not be printed") || !deviceFree(t) {
		t.Fatalf("closed stdout: %s", &w.stderr)
	}
}

func TestPlainUseDoesNotJumpTheQueue(t *testing.T) {
	queueFixture(t)
	_, lockpath, _ := paths(queueDevice)
	own, err := joinQueue(queueDevice, "next", lockpath)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Use("android", "plain", 0); codeOf(err) != "busy" || !strings.Contains(err.Error(), `is free, next in line: "next"`) || !strings.Contains(err.Error(), "--wait") {
		t.Fatalf("plain use on a free device: %v", err)
	}
	if reserved, err := List(); err != nil || len(reserved) != 1 || reserved[0].Reserved || !slices.Equal(reserved[0].Waiting, []string{"next"}) {
		t.Fatalf("list: %+v, %v", reserved, err)
	}
	own.leave()
	id := holdDevice(t, queueDevice, "plain")
	next := startWaiter(t, "android", "next", "1m")
	awaitQueue(t, "next")
	if _, _, err := Use("android", "plain", 0); codeOf(err) != "busy" || !strings.Contains(err.Error(), `taken by "plain"`) || !strings.Contains(err.Error(), `Waiting: "next"`) {
		t.Fatalf("plain use on a taken device: %v", err)
	}
	release(t, id)
	release(t, next.reserved(t))
}

// Two waiters and a caller that ignores the queue, as an older version does, all go for the device
// as it comes free.
func TestOneWinnerWhenTheDeviceComesFree(t *testing.T) {
	dir := queueFixture(t)
	listAllTheTime(t)
	for range 3 {
		id := holdDevice(t, queueDevice, "holder")
		waiters := []*waiterProcess{startWaiter(t, "android", "same", "1m"), startWaiter(t, "android", "same", "1m")}
		awaitQueue(t, "same", "same")
		var jumped string
		var racing sync.WaitGroup
		racing.Add(1)
		go func() {
			defer racing.Done()
			for range 20 {
				if jumped, _, _ = start(context.Background(), queueDevice, "old version", 0); jumped != "" {
					return
				}
			}
		}()
		release(t, id)
		racing.Wait()
		if jumped != "" {
			if holder, err := List(); err != nil || len(holder) != 1 || holder[0].Owner != "old version" && holder[0].Owner != "same" {
				t.Fatalf("list: %+v, %v", holder, err)
			}
			release(t, jumped)
		}
		var first, second *waiterProcess
		select {
		case <-waiters[0].exited:
			first, second = waiters[0], waiters[1]
		case <-waiters[1].exited:
			first, second = waiters[1], waiters[0]
		case <-time.After(patience):
			t.Fatal("nobody got the device")
		}
		id = first.reserved(t)
		awaitQueue(t, "same")
		time.Sleep(200 * time.Millisecond)
		if !second.running() {
			t.Fatalf("both waiters ended: %s", &second.stderr)
		}
		release(t, id)
		release(t, second.reserved(t))
		noTickets(t, dir)
	}
}

func TestAWaiterWithoutItsTicketStops(t *testing.T) {
	dir := queueFixture(t)
	id := holdDevice(t, queueDevice, "holder")
	w := startWaiter(t, "android", "lost", "1m")
	awaitQueue(t, "lost")
	left, _ := filepath.Glob(filepath.Join(dir, "*"+ticketMark+"*"))
	if len(left) != 1 || os.Remove(left[0]) != nil {
		t.Fatalf("tickets: %q", left)
	}
	release(t, id)
	w.end(t, 1)
	if w.stdout.Len() != 0 || !strings.Contains(w.stderr.String(), "Lost the place in line") {
		t.Fatalf("stdout %q, stderr %q", &w.stdout, &w.stderr)
	}
	if !deviceFree(t) {
		t.Fatal("a waiter without a ticket reserved the device")
	}
}

func TestAWaiterGetsTheWarmRunner(t *testing.T) {
	dir := queueFixture(t)
	t.Setenv("NIDUS_DEVICE_TEST_WARM", "1m")
	t.Cleanup(func() {
		os.WriteFile(filepath.Join(dir, "stop-backend"), nil, 0600)
		_, lockpath, _ := paths(warmDevice)
		awaitFree(t, lockpath)
	})
	id := holdDevice(t, warmDevice, "holder")
	w := startWaiter(t, "ios", "next", "1m")
	awaitQueue(t, "next")
	release(t, id)
	release(t, w.reserved(t))
	if starts(t, dir) != 1 {
		t.Fatalf("%d backends were started", starts(t, dir))
	}
}

func TestWaitingNeedsADevice(t *testing.T) {
	dir := queueFixture(t)
	holdDevice(t, queueDevice, "holder")
	w := startWaiter(t, queueDevice, "waiting", "1m")
	awaitQueue(t, "waiting")
	setPresent(t, dir, false)
	w.end(t, 1)
	if !strings.Contains(w.stderr.String(), "Stopped waiting. Nothing was reserved. adb doesn't see emulator-5554.") {
		t.Fatalf("stderr %q", &w.stderr)
	}
	noTickets(t, dir)

	for _, target := range []string{"ios", "android", queueDevice, warmDevice, "windows"} {
		_, _, err := UseWhenFree(context.Background(), target, "x", 0, time.Hour, func(string) { t.Errorf("%s: waited", target) })
		if code := codeOf(err); code != "no_device" && code != "usage" {
			t.Errorf("%s: %v", target, err)
		}
	}
	unauthorized := "List of devices attached\nemulator-5554\tunauthorized\n"
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(unauthorized), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := UseWhenFree(context.Background(), queueDevice, "x", 0, time.Hour, nil); codeOf(err) != "device_unauthorized" {
		t.Errorf("unauthorized: %v", err)
	}
}

// The built command, against a device that a fixture session holds.
func TestWaitingWithTheRealCommand(t *testing.T) {
	queueFixture(t)
	binary := filepath.Join(t.TempDir(), "device")
	if output, err := exec.Command("go", "build", "-o", binary, "../../cmd/device").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	run := func(args ...string) *waiterProcess {
		w := &waiterProcess{command: exec.Command(binary, args...)}
		w.command.Stdout = &w.stdout
		w.run(t)
		return w
	}
	holdDevice(t, queueDevice, "holder")
	first := run("use", "android", "--as", "first", "--wait", "1m")
	awaitQueue(t, "first")
	second := run("use", "android", "--as", "second", "--wait=300ms", "--json")
	second.end(t, 3)
	if !strings.Contains(second.stdout.String(), `"wait_timeout"`) {
		t.Fatalf("timeout: %s", &second.stdout)
	}
	list := run()
	list.end(t, 0)
	plain := run("use", "android", "--as", "plain")
	plain.end(t, 3)
	for _, output := range []string{list.stdout.String(), plain.stderr.String()} {
		if !strings.Contains(output, `taken by "holder"`) || !strings.Contains(output, `Waiting: "first"`) {
			t.Fatalf("output: %s", output)
		}
	}
	list = run("--json")
	list.end(t, 0)
	if !strings.Contains(list.stdout.String(), `"waiting":["first"]`) {
		t.Fatalf("list --json: %s", &list.stdout)
	}
	first.command.Process.Signal(syscall.SIGINT)
	first.end(t, 130)
	t.Logf("waiting:\n%s\ntimeout:\n%s\n%s\nplain use:\n%s", &first.stderr, &second.stderr, &second.stdout, &plain.stderr)
}
