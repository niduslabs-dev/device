package session

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/trail"
)

const (
	fixtureTrail = "NIDUS_DEVICE_TEST_TRAIL"

	secretMark = "MARKERq7x"
	trailPhone = "3A011FDJH000AB"
	trailWiFi  = "192.168.88.7:40395"
)

func trailElement(role, label, value string, y int) protocol.Element {
	return protocol.Element{Role: role, Label: label, Value: value, ID: label, X: 10, Y: y, Width: 200, Height: 40, Order: y, End: y, Blocks: true}
}

// newTrailApp is a stand-in app with a password on its screen. Home opens Details, and Refuses can't be touched.
func newTrailApp() fakeBackend {
	title := "Start"
	return fakeBackend{call: func(_ context.Context, command protocol.Command) (protocol.Result, error) {
		switch command.Op {
		case "tap":
			if command.Y > 200 {
				return protocol.Result{}, fmt.Errorf("%w: refused", protocol.ErrNotSent)
			}
			title = "Details"
		case "logs":
			return protocol.Result{Text: "log " + secretMark}, nil
		case "react":
			return protocol.Result{Components: []protocol.Component{{Name: secretMark}}}, nil
		case "snapshot":
			password := trailElement("text-field", "Password", secretMark+"pw", 160)
			password.Secret = true
			return protocol.Result{App: "test.app", FrameUnit: "px", Elements: []protocol.Element{
				trailElement("button", "Home", "", 10), trailElement("text", title, "", 60),
				trailElement("text-field", "Name", "", 110), password, trailElement("button", "Refuses", "", 210),
			}}, nil
		}
		return protocol.Result{}, nil
	}}
}

// trailFixture returns the trail's folder.
func trailFixture(t *testing.T) string {
	t.Helper()
	dir := useFixture(t, "1m")
	t.Setenv(fixtureTrail, "1")
	return trail.Dir(dir)
}

func reserveTrail(t *testing.T, device string) string {
	t.Helper()
	id, _, err := useResolved(device, "tester", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Done(id) })
	return id
}

func act(t *testing.T, id string, request protocol.Request) protocol.Response {
	t.Helper()
	response, err := Call(id, request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func finish(t *testing.T, id string) {
	t.Helper()
	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
}

func refOf(t *testing.T, response protocol.Response, label string) string {
	t.Helper()
	for _, element := range response.Elements {
		if element.Label == label {
			return element.Ref
		}
	}
	t.Fatalf("%q is not in %+v", label, response)
	return ""
}

func saved(t *testing.T, dir string, count int) []trail.Record {
	t.Helper()
	list, err := trail.Sessions(dir)
	if err != nil || len(list) != count {
		t.Fatalf("%d sessions are saved, want %d: %+v, %v", len(list), count, list, err)
	}
	var records []trail.Record
	for _, summary := range list {
		record, err := trail.Open(dir, summary.Number)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	return records
}

func TestASessionIsSaved(t *testing.T) {
	dir := trailFixture(t)
	id := reserveTrail(t, queueDevice)
	current, err := readRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	if notice := TrailNotice(id); notice != "" {
		t.Fatalf("an emulator got a notice: %s", notice)
	}
	act(t, id, protocol.Request{Op: "open", App: "test://" + secretMark + ":pw@host/path?token=" + secretMark + "#" + secretMark})
	screen := act(t, id, protocol.Request{Op: "see"})
	tapped := act(t, id, protocol.Request{Op: "tap", Ref: refOf(t, screen, "Home")})
	refused := act(t, id, protocol.Request{Op: "tap", Ref: refOf(t, tapped, "Refuses")})
	if tapped.Failure != nil || refused.Failure == nil || refused.Failure.Code != "not_sent" {
		t.Fatalf("got %+v and %+v", tapped, refused)
	}
	act(t, id, protocol.Request{Op: "tap", Ref: "e99"})
	act(t, id, protocol.Request{Op: "type", Ref: refOf(t, tapped, "Name"), Text: secretMark})
	act(t, id, protocol.Request{Op: "type", Ref: refOf(t, tapped, "Password"), Text: secretMark})
	act(t, id, protocol.Request{Op: "logs", Last: time.Minute})
	act(t, id, protocol.Request{Op: "react", Port: 8081})
	act(t, id, protocol.Request{Op: "tap", Ref: refOf(t, tapped, "Home"), Expect: "nowhere"})
	finish(t, id)

	record := saved(t, dir, 1)[0]
	if record.Device != queueDevice || record.Owner != "tester" || record.Ended != endedDone || record.Steps != 10 || record.Missing != 0 {
		t.Fatalf("got %+v", record.Summary)
	}
	ops := ""
	for _, step := range record.Saved {
		ops += step.Op + " "
	}
	if ops != "open see tap tap tap type type logs react tap " {
		t.Fatalf("got steps %s", ops)
	}
	title := func(number int) string {
		if screen, ok := record.Screens[number]; ok {
			return screen.Elements[1].Label
		}
		return ""
	}
	opened, seen, tap, refusedTap, stale := record.Saved[0], record.Saved[1], record.Saved[2], record.Saved[3], record.Saved[4]
	if !opened.Sent || opened.App != "test://host/path" || opened.Printed != 0 || opened.Before != 0 || title(opened.After) != "Start" {
		t.Fatalf("open: %+v", opened)
	}
	if seen.Sent || seen.Points != nil || seen.Before != 0 || seen.After == 0 {
		t.Fatalf("see: %+v", seen)
	}
	if !tap.Sent || len(tap.Points) != 1 || tap.Points[0] != [2]int{110, 30} || tap.Element == nil || tap.Element.Label != "Home" ||
		title(tap.Printed) != "Start" || title(tap.Before) != "Start" || title(tap.After) != "Details" {
		t.Fatalf("tap: %+v", tap)
	}
	if refusedTap.Sent || refusedTap.Points != nil || refusedTap.Code != "not_sent" || title(refusedTap.Before) != "Details" || refusedTap.After != 0 {
		t.Fatalf("refused tap: %+v", refusedTap)
	}
	if stale.Sent || stale.Before != 0 || stale.Code != "stale_ref" {
		t.Fatalf("stale ref: %+v", stale)
	}
	if name, password := record.Saved[5], record.Saved[6]; name.Characters == nil || *name.Characters != len(secretMark) || password.Characters != nil || !password.Sent {
		t.Fatalf("type: %+v and %+v", name, password)
	}
	if expected := record.Saved[9]; !expected.Sent || expected.Printed == 0 || expected.Before != 0 || expected.Code != "expect_not_seen" {
		t.Fatalf("tap --expect: %+v", expected)
	}

	// The runner's log is searched too.
	_, lockpath, _ := paths(queueDevice)
	log, err := os.ReadFile(strings.TrimSuffix(lockpath, ".lock") + ".log")
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("got files %v, %v", files, err)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v, %v", path, info, err)
		}
		log = append(log, data...)
	}
	for _, secret := range []string{secretMark, id, current.Token} {
		if bytes.Contains(log, []byte(secret)) {
			t.Fatalf("%q was saved", secret)
		}
	}
}

func TestAKilledRunnerLeavesItsTrail(t *testing.T) {
	warmFixture(t, "1m")
	t.Setenv(fixtureTrail, "1")
	state, _ := stateDir()
	id := reserveTrail(t, warmDevice)
	act(t, id, protocol.Request{Op: "see"})
	eventually(t, "the step is saved", func() bool {
		list, _ := trail.Sessions(trail.Dir(state))
		return len(list) == 1 && list[0].Steps == 1
	})
	if err := syscall.Kill(warmRunnerPID(t, state), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_, lockpath, _ := paths(warmDevice)
	awaitFree(t, lockpath)
	record := saved(t, trail.Dir(state), 1)[0]
	if len(record.Saved) != 1 || record.Ended == endedDone || record.Ended == "" {
		t.Fatalf("got %+v", record.Summary)
	}
}

func TestAWarmTakeoverStartsANewTrail(t *testing.T) {
	state := warmFixture(t, "1m")
	t.Setenv(fixtureTrail, "1")
	dir := trail.Dir(state)
	first := reserveTrail(t, warmDevice)
	screen := act(t, first, protocol.Request{Op: "see"})
	act(t, first, protocol.Request{Op: "tap", Ref: refOf(t, screen, "Home")})
	finish(t, first)
	if record := saved(t, dir, 1)[0]; record.Ended != endedDone {
		t.Fatalf("the first trail is still open: %+v", record.Summary)
	}
	second := reserveTrail(t, warmDevice)
	act(t, second, protocol.Request{Op: "see"})
	finish(t, second)
	if err := trail.Switch(dir, "", false); err != nil {
		t.Fatal(err)
	}
	third := reserveTrail(t, warmDevice)
	act(t, third, protocol.Request{Op: "see"})
	finish(t, third)
	if starts(t, state) != 1 {
		t.Fatalf("%d backends were started", starts(t, state))
	}
	records := saved(t, dir, 2)
	if after := records[0]; after.Steps != 1 || after.Saved[0].Printed != 0 || after.Ended != endedDone || records[1].Steps != 2 {
		t.Fatalf("got %+v and %+v", after, records[1].Summary)
	}
}

func TestTurningTheTrailOffAndOn(t *testing.T) {
	dir := trailFixture(t)
	turn := func(on bool) {
		t.Helper()
		if err := trail.Switch(dir, "", on); err != nil {
			t.Fatal(err)
		}
	}
	turn(false)
	id := reserveTrail(t, queueDevice)
	act(t, id, protocol.Request{Op: "see"})
	turn(true)
	act(t, id, protocol.Request{Op: "see"})
	finish(t, id)
	saved(t, dir, 0)

	id = reserveTrail(t, queueDevice)
	act(t, id, protocol.Request{Op: "see"})
	eventually(t, "the step is saved", func() bool {
		list, _ := trail.Sessions(dir)
		return len(list) == 1 && list[0].Steps == 1
	})
	turn(false)
	act(t, id, protocol.Request{Op: "see"})
	finish(t, id)
	if record := saved(t, dir, 1)[0]; len(record.Saved) != 1 || record.Stopped != trail.StoppedOff || record.StoppedAt != 2 {
		t.Fatalf("got %+v", record.Summary)
	}
}

func TestAPhoneIsSavedOnlyWhenTurnedOn(t *testing.T) {
	dir := trailFixture(t)
	numbers := map[string]string{trailPhone: trailPhone, trailWiFi: trailPhone, "R58M123ABC": "R58M123ABC"}
	asked := fakeADB(t, numbers)
	for _, serial := range []string{trailPhone, trailWiFi} {
		id := reserveTrail(t, "android:"+serial)
		act(t, id, protocol.Request{Op: "see"})
		if notice := TrailNotice(id); notice != "" {
			t.Fatalf("a phone that is off got a notice: %s", notice)
		}
		finish(t, id)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("a folder was made for a phone that is off: %v", err)
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Fatal("a phone was asked for its serial number while no phone is on")
	}
	if err := trail.Switch(dir, trailPhone, true); err != nil {
		t.Fatal(err)
	}
	for index, serial := range []string{trailPhone, trailWiFi} {
		id := reserveTrail(t, "android:"+serial)
		act(t, id, protocol.Request{Op: "see"})
		if notice := TrailNotice(id); !strings.HasSuffix(notice, "device trail off android:"+serial) || strings.Contains(notice, "\n") {
			t.Fatalf("notice: %q", notice)
		}
		finish(t, id)
		saved(t, dir, index+1)
	}
	// Another phone, and one whose serial number can't be read.
	for _, serial := range []string{"R58M123ABC", "unknown"} {
		id := reserveTrail(t, "android:"+serial)
		act(t, id, protocol.Request{Op: "see"})
		finish(t, id)
	}
	saved(t, dir, 2)
}

func TestAnUnwritableTrailChangesNothing(t *testing.T) {
	dir := trailFixture(t)
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone", "trail"), dir); err != nil {
		t.Fatal(err)
	}
	id := reserveTrail(t, queueDevice)
	screen := act(t, id, protocol.Request{Op: "see"})
	if response := act(t, id, protocol.Request{Op: "tap", Ref: refOf(t, screen, "Home")}); response.Failure != nil {
		t.Fatal(response.Failure)
	}
	finish(t, id)
	_, lockpath, _ := paths(queueDevice)
	log, _ := os.ReadFile(strings.TrimSuffix(lockpath, ".lock") + ".log")
	if strings.Count(string(log), "the trail is not complete") != 1 || strings.Contains(string(log), secretMark) {
		t.Fatalf("the runner's log: %q", log)
	}
}

// BenchmarkStep is what a call costs in the runner, on a screen of 120 elements, without the time
// that an action waits for the screen. The writer's own work is BenchmarkSave in the trail package.
func BenchmarkStep(b *testing.B) {
	var elements []protocol.Element
	for index := range 120 {
		elements = append(elements, protocol.Element{Role: "button", Label: fmt.Sprintf("Row %d", index), X: 10, Y: index * 20, Width: 200, Height: 20, Order: index + 1, End: index + 1, Blocks: true})
	}
	for _, on := range []bool{false, true} {
		b.Run(fmt.Sprintf("trail=%t", on), func(b *testing.B) {
			reads := 0
			r := &runner{token: "t", view: Status{Op: opReady}, executor: protocol.Executor{Observe: on, Backend: fakeBackend{call: func(context.Context, protocol.Command) (protocol.Result, error) {
				reads++
				changed := append([]protocol.Element(nil), elements...)
				changed[0].Value = fmt.Sprint(reads)
				return protocol.Result{Elements: changed}, nil
			}}}}
			if on {
				r.trail = trail.Start(b.TempDir(), trail.Session{Device: queueDevice}, trail.Target{}, io.Discard)
			}
			for b.Loop() {
				request := httptest.NewRequest("POST", "/call", strings.NewReader(`{"op":"see"}`))
				request.Header.Set("Authorization", "Bearer t")
				answer := httptest.NewRecorder()
				r.call(answer, request)
				if answer.Code != http.StatusOK {
					b.Fatal(answer.Body)
				}
			}
			b.StopTimer()
			r.trail.Close(endedDone)
		})
	}
}
