package trail

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

var emulator = Session{Device: "android:emulator-5554", Owner: "me", Version: "1"}

func tap(label string) Call {
	return Call{
		Request: protocol.Request{Op: "tap", Ref: "e1"}, Started: time.Now(), Took: 120 * time.Millisecond,
		Observed: protocol.Observed{Printed: viewOf(field("e1", "a", "", 10)), Before: viewOf(field("", "a", "", 10)), After: viewOf(field("e1", "a", label, 10)), Sent: true, X: 5, Y: 6},
	}
}

func only(t *testing.T, dir string) Record {
	t.Helper()
	list, err := Sessions(dir)
	if err != nil || len(list) != 1 {
		t.Fatalf("got %v, %v", list, err)
	}
	record, err := Open(dir, list[0].Number)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func waitFor(t *testing.T, what string, met func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !met(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func TestWriteAndRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	w := Start(dir, emulator, Target{}, io.Discard)
	w.Add(tap("one"))
	w.Add(tap("one"))
	w.Close("done")
	record := only(t, dir)
	if record.Steps != 2 || record.Missing != 0 || record.Ended != "done" || record.Device != emulator.Device || record.Owner != "me" {
		t.Fatalf("got %+v", record.Summary)
	}
	first, second := record.Saved[0], record.Saved[1]
	if len(record.Screens) != 2 || first.Before != first.Printed || second.After != first.After || first.Milliseconds != 120 {
		t.Fatalf("screens were not shared: %+v %+v", first, second)
	}
	for path, want := range map[string]os.FileMode{dir: 0700, filePath(dir, record.Number): 0600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, %v", path, info.Mode(), err)
		}
	}
}

func TestTwoSessionsAtOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			w := Start(dir, emulator, Target{}, io.Discard)
			for range 20 {
				w.Add(tap("x"))
			}
			w.Close("done")
		}()
	}
	group.Wait()
	list, err := Sessions(dir)
	if err != nil || len(list) != 8 {
		t.Fatalf("got %d sessions, %v", len(list), err)
	}
	for index, summary := range list {
		if summary.Number != 8-index || summary.Steps != 20 || summary.Missing != 0 {
			t.Errorf("got %+v", summary)
		}
	}
}

func TestNumbersAreNotReused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	Start(dir, emulator, Target{}, io.Discard).Close("done")
	clean(dir, time.Now().Add(Life+time.Hour), MaxTotal)
	Start(dir, emulator, Target{}, io.Discard).Close("done")
	if record := only(t, dir); record.Number != 2 {
		t.Fatalf("got number %d", record.Number)
	}
}

// TestKilledRunner kills a process that is writing, and reads what it left.
func TestKilledRunner(t *testing.T) {
	if dir := os.Getenv("TRAIL_TEST_KILLED"); dir != "" {
		w := Start(dir, emulator, Target{}, io.Discard)
		for {
			w.Add(tap("x"))
			time.Sleep(time.Millisecond)
		}
	}
	dir := filepath.Join(t.TempDir(), Name)
	command := exec.Command(os.Args[0], "-test.run=^TestKilledRunner$")
	command.Env = append(os.Environ(), "TRAIL_TEST_KILLED="+dir)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "steps", func() bool {
		list, _ := Sessions(dir)
		return len(list) == 1 && list[0].Steps > 5 && list[0].Ended == EndedRunning
	})
	command.Process.Signal(syscall.SIGKILL)
	command.Wait()
	record := only(t, dir)
	if record.Ended != EndedStopped || record.Missing != 0 || len(record.Saved) != record.Steps {
		t.Fatalf("got %+v", record.Summary)
	}
	// A line cut short at any place leaves the steps before it.
	path := filePath(dir, record.Number)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data[:len(data)-20], 0600); err != nil {
		t.Fatal(err)
	}
	if cut := only(t, dir); len(cut.Saved) != record.Steps-1 {
		t.Fatalf("a cut line left %d steps of %d", len(cut.Saved), record.Steps)
	}
}

func TestFullDisk(t *testing.T) {
	for name, partly := range map[string]bool{"nothing written": false, "partly written": true} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), Name)
			var log strings.Builder
			w := newWriter(dir, emulator, Target{}, &log)
			writes := 0
			w.write = func(file *os.File, data []byte) (int, error) {
				// The first line and step 1 fit, step 2 doesn't, step 3 does again.
				if writes++; writes != 3 {
					return file.Write(data)
				}
				if partly {
					written, _ := file.Write(data[:len(data)/2])
					return written, syscall.ENOSPC
				}
				return 0, syscall.ENOSPC
			}
			go w.run()
			for _, label := range []string{"one", "two", "three"} {
				w.Add(tap(label))
			}
			w.Close("done")
			record := only(t, dir)
			if record.Steps != 3 || record.Missing != 1 || len(record.Saved) != 2 || record.Saved[1].Number != 3 {
				t.Fatalf("got %+v", record.Summary)
			}
			after := record.Screens[record.Saved[1].After]
			if len(after.Elements) != 1 || after.Elements[0].Value != "three" {
				t.Fatalf("step 3 refers to the wrong screen: %+v", after)
			}
			if strings.Count(log.String(), "\n") != 1 || !strings.Contains(log.String(), "no space") {
				t.Fatalf("logged %q", log.String())
			}
		})
	}
}

func TestUnwritableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(state, 0700)
	var log strings.Builder
	w := Start(Dir(state), emulator, Target{}, &log)
	w.Add(tap(marker))
	w.Add(tap(marker))
	w.Close("done")
	if strings.Count(log.String(), "\n") != 1 || strings.Contains(log.String(), marker) {
		t.Fatalf("logged %q", log.String())
	}
	if list, err := Sessions(Dir(state)); err != nil || list != nil {
		t.Fatalf("got %v, %v", list, err)
	}
}

func TestSlowDiskNeverHoldsUpACall(t *testing.T) {
	w := newWriter(filepath.Join(t.TempDir(), Name), emulator, Target{}, io.Discard)
	release := make(chan struct{})
	w.write = func(file *os.File, data []byte) (int, error) {
		<-release
		return file.Write(data)
	}
	go w.run()
	start := time.Now()
	for range queued * 2 {
		w.Add(tap("x"))
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("%d calls took %s", queued*2, took)
	}
	if w.missed.Load() == 0 {
		t.Fatal("no step was dropped")
	}
	start = time.Now()
	w.Close("done")
	if took := time.Since(start); took > closeWait+time.Second {
		t.Fatalf("close took %s", took)
	}
	close(release)
	<-w.done
}

func TestSessionLimit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	w := newWriter(dir, emulator, Target{}, io.Discard)
	w.limit = 4000
	go w.run()
	for range 50 {
		w.Add(tap("x"))
	}
	w.Close("done")
	record := only(t, dir)
	if record.Stopped != StoppedFull || record.StoppedAt != len(record.Saved)+1 || record.Missing != 0 || record.Steps != 50 || record.Ended != "done" {
		t.Fatalf("got %+v", record.Summary)
	}
	if info, _ := os.Stat(filePath(dir, record.Number)); info.Size() > w.limit+500 {
		t.Fatalf("the file has %d bytes", info.Size())
	}
}

func TestSwitches(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	phone, other, unread := Target{Phone: true, Serial: "A1"}, Target{Phone: true, Serial: "B2"}, Target{Phone: true}
	check := func(what string, wants ...bool) {
		t.Helper()
		got := []bool{Enabled(dir, Target{}), Enabled(dir, phone), Enabled(dir, other), Enabled(dir, unread)}
		if !slices.Equal(got, wants) {
			t.Fatalf("%s: got %v, want %v", what, got, wants)
		}
	}
	change := func(serial string, on bool) {
		t.Helper()
		if err := Switch(dir, serial, on); err != nil {
			t.Fatal(err)
		}
	}
	check("at first", true, false, false, false)
	change("A1", true)
	check("phone on", true, true, false, false)
	change("", false)
	check("all off", false, false, false, false)
	change("", true)
	check("on again", true, true, false, false)
	change("A1", false)
	check("phone off", true, false, false, false)
	if err := os.WriteFile(filepath.Join(dir, settingsFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check("unreadable settings", false, false, false, false)

	w := Start(dir, emulator, Target{}, io.Discard)
	w.Add(tap("x"))
	w.Close("done")
	if list, _ := Sessions(dir); len(list) != 0 {
		t.Fatalf("a session was saved while off: %v", list)
	}
}

func TestOffStopsARunningSession(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	w := Start(dir, emulator, Target{}, io.Discard)
	w.Add(tap("one"))
	waitFor(t, "the first step", func() bool {
		list, _ := Sessions(dir)
		return len(list) == 1 && list[0].Steps == 1
	})
	Switch(dir, "", false)
	w.Add(tap(marker))
	waitFor(t, "the stop", func() bool {
		list, _ := Sessions(dir)
		return len(list) == 1 && list[0].Stopped == StoppedOff
	})
	Switch(dir, "", true)
	w.Add(tap(marker))
	w.Close("done")
	record := only(t, dir)
	if len(record.Saved) != 1 || record.StoppedAt != 2 || record.Missing != 0 {
		t.Fatalf("got %+v", record.Summary)
	}
	data, _ := os.ReadFile(filePath(dir, record.Number))
	mustLack(t, string(data), marker)
}

func TestClean(t *testing.T) {
	dir := filepath.Join(t.TempDir(), Name)
	var sizes int64
	age := func(number int, by time.Duration) {
		then := time.Now().Add(-by)
		if err := os.Chtimes(filePath(dir, number), then, then); err != nil {
			t.Fatal(err)
		}
	}
	for number := 1; number <= 5; number++ {
		w := Start(dir, emulator, Target{}, io.Discard)
		if number == 2 {
			defer w.Close("done")
			waitFor(t, "the file", func() bool { _, err := Open(dir, 2); return err == nil })
			continue
		}
		w.Close("done")
	}
	age(1, Life+time.Hour)
	age(2, Life+time.Hour)
	clean(dir, time.Now(), MaxTotal)
	if left, _ := numbers(dir); !slices.Equal(left, []int{2, 3, 4, 5}) {
		t.Fatalf("by age left %v", left)
	}
	for _, number := range []int{2, 5} {
		info, _ := os.Stat(filePath(dir, number))
		sizes += info.Size()
	}
	clean(dir, time.Now(), sizes)
	if left, _ := numbers(dir); !slices.Equal(left, []int{2, 5}) {
		t.Fatalf("by size left %v", left)
	}
	clean(dir, time.Now(), 0)
	if left, _ := numbers(dir); !slices.Equal(left, []int{2}) {
		t.Fatalf("the running session's file is gone: %v", left)
	}
}

func TestNoSuchSession(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), Name), 7); !errors.Is(err, ErrNone) {
		t.Fatalf("got %v", err)
	}
	var none *Writer
	none.Add(Call{})
	none.Close("done")
}

func BenchmarkAdd(b *testing.B) {
	w := Start(filepath.Join(b.TempDir(), Name), emulator, Target{}, io.Discard)
	call := tap("x")
	for b.Loop() {
		w.Add(call)
	}
	w.Close("done")
}

// BenchmarkSave is the writer's work in the background for an action with two new screens of 120 elements.
func BenchmarkSave(b *testing.B) {
	w := newWriter(filepath.Join(b.TempDir(), Name), emulator, Target{}, io.Discard)
	w.limit = 1 << 40
	step := 0
	screen := func(ref string) *protocol.View {
		var elements []protocol.Element
		for row := range 120 {
			element := field("", "row "+strconv.Itoa(row), strconv.Itoa(step), 20*row)
			if ref != "" {
				element.Ref = ref + strconv.Itoa(row)
			}
			elements = append(elements, element)
		}
		return viewOf(elements...)
	}
	for b.Loop() {
		b.StopTimer()
		step++
		call := tap("")
		call.number, call.Observed.Printed, call.Observed.Before, call.Observed.After = step, screen("e"), screen(""), screen("f")
		b.StartTimer()
		w.save(call)
	}
	if w.missed.Load() > 0 || w.stopped {
		b.Fatal("steps were not saved")
	}
	w.file.Close()
}
