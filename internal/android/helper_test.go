package android

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// fakeADB puts an adb on PATH whose helper session runs the given shell script.
func fakeADB(t *testing.T, session string) string {
	t.Helper()
	directory := t.TempDir()
	script := `#!/bin/sh
d="` + directory + `"
[ "$1" = start-server ] && exit 0
case "$3 $4" in
"shell -T") ;;
"shell input") : > "$d/input"; exit 0 ;;
*) exit 0 ;;
esac
` + session + "\n"
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	return directory
}

func openFakeAndroid(t *testing.T) *androidBackend {
	t.Helper()
	lock, err := os.OpenFile(filepath.Join(t.TempDir(), "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	b, err := New("emulator-5554", lock)
	if err != nil {
		t.Fatal(err)
	}
	a := b.(*androidBackend)
	t.Cleanup(func() {
		if a.helper.alive() {
			a.helper.cmd.Process.Kill()
			<-a.helper.exited
		}
	})
	return a
}

const answerSnapshot = `answer() {
  body="<hierarchy><node text=\"$2\" class=\"android.widget.TextView\" bounds=\"[10,20][110,70]\"></node></hierarchy>"
  printf 'ok %s %s\n%s' "$1" "${#body}" "$body"
}
echo "ready 1"
`

func TestAndroidSnapshotComesFromHelper(t *testing.T) {
	fakeADB(t, answerSnapshot+`while read id op; do answer "$id" "Screen$id"; done`)
	a := openFakeAndroid(t)
	for _, label := range []string{"Screen1", "Screen2"} {
		result, err := a.Call(context.Background(), protocol.Command{Op: "snapshot"})
		if err != nil {
			t.Fatal(err)
		}
		want := protocol.Element{Label: label, Role: "android.widget.TextView", X: 10, Y: 20, Width: 100, Height: 50, Order: 2, End: 2}
		if result.FrameUnit != "px" || len(result.Elements) != 1 || result.Elements[0] != want {
			t.Fatalf("unexpected snapshot: %+v", result)
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if a.helper.alive() {
		t.Fatal("helper survived Close")
	}
}

func TestAndroidLateHelperAnswerIsDiscarded(t *testing.T) {
	fakeADB(t, answerSnapshot+`read id op
/bin/sleep 0.5
answer "$id" Old
while read id op; do answer "$id" New; done`)
	a := openFakeAndroid(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := a.Call(ctx, protocol.Command{Op: "snapshot"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected a timeout, got %v", err)
	}
	result, err := a.Call(context.Background(), protocol.Command{Op: "snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Elements) != 1 || result.Elements[0].Label != "New" {
		t.Fatalf("a late answer was served: %+v", result)
	}
}

func TestAndroidHelperErrorKeepsSession(t *testing.T) {
	fakeADB(t, answerSnapshot+`read id op
printf 'err %s 9\nno window' "$id"
while read id op; do answer "$id" New; done`)
	a := openFakeAndroid(t)
	if _, err := a.Call(context.Background(), protocol.Command{Op: "snapshot"}); err == nil || !strings.Contains(err.Error(), "no window") {
		t.Fatalf("expected the helper's error, got %v", err)
	}
	if _, err := a.Call(context.Background(), protocol.Command{Op: "snapshot"}); err != nil {
		t.Fatal(err)
	}
}

func TestAndroidHelperDeathStopsReadsAndActions(t *testing.T) {
	directory := fakeADB(t, `echo "ready 1"
read id op
echo "boom" >&2
exit 7`)
	a := openFakeAndroid(t)
	_, err := a.Call(context.Background(), protocol.Command{Op: "snapshot"})
	if !errors.Is(err, errHelperStopped) {
		t.Fatalf("expected a stopped helper, got %v", err)
	}
	for _, op := range []string{"tap", "back", "scroll", "snapshot"} {
		if _, err := a.Call(context.Background(), protocol.Command{Op: op}); !errors.Is(err, protocol.ErrBackendStopped) {
			t.Fatalf("%s after helper death: %v", op, err)
		}
	}
	if _, err := os.Stat(filepath.Join(directory, "input")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("input was sent after the helper died")
	}
	r := &protocol.Executor{Backend: a}
	if response := r.Execute(context.Background(), protocol.Request{Op: "see"}); response.Failure == nil || response.Failure.Code != "backend_stopped" {
		t.Fatalf("expected backend_stopped, got %+v", response.Failure)
	}
}

func TestAndroidInputOutcomes(t *testing.T) {
	for _, test := range []struct {
		name    string
		answer  string
		unknown bool
		notSent bool
		inert   bool
		untyped bool
	}{
		{name: "sent", answer: `printf 'ok %s 0\n' "$id"`},
		{name: "inert", answer: `printf 'ok %s 5\ninert' "$id"`, inert: true},
		{name: "refused", answer: `printf 'unsent %s 9\nno window' "$id"`, notSent: true},
		{name: "focused, not typed", answer: `printf 'untyped %s 19\nthe field went away' "$id"`, untyped: true},
		{name: "failed", answer: `printf 'err %s 9\nno window' "$id"`, unknown: true},
		{name: "helper died with it", answer: `exit 7`, unknown: true},
		{name: "no answer in time", answer: `:`, unknown: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := fakeADB(t, "")
			script := answerSnapshot + `while read id op rest; do echo "$op" >> "` + directory + `/requests"
` + test.answer + `
done`
			data, err := os.ReadFile(filepath.Join(directory, "adb"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "adb"), append(data, script...), 0700); err != nil {
				t.Fatal(err)
			}
			a := openFakeAndroid(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			result, err := a.Call(ctx, protocol.Command{Op: "tap", X: 1, Y: 2})
			unknown := err != nil && !errors.Is(err, protocol.ErrNotSent) && !errors.Is(err, protocol.ErrNotTyped) && !errors.Is(err, protocol.ErrBackendStopped) && !errors.Is(err, protocol.ErrUnsupported)
			if unknown != test.unknown || errors.Is(err, protocol.ErrNotSent) != test.notSent || errors.Is(err, protocol.ErrNotTyped) != test.untyped || result.Inert != test.inert {
				t.Fatalf("got %+v, %v", result, err)
			}
			requests, _ := os.ReadFile(filepath.Join(directory, "requests"))
			if string(requests) != "tap\n" {
				t.Fatalf("helper got %q", requests)
			}
		})
	}
}

func TestAndroidHomeGoesThroughHelper(t *testing.T) {
	directory := fakeADB(t, "")
	script := answerSnapshot + `while read id op rest; do echo "$op" >> "` + directory + `/requests"
printf 'ok %s 0\n' "$id"
done`
	data, err := os.ReadFile(filepath.Join(directory, "adb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "adb"), append(data, script...), 0700); err != nil {
		t.Fatal(err)
	}
	a := openFakeAndroid(t)
	if _, err := a.Call(context.Background(), protocol.Command{Op: "home"}); err != nil {
		t.Fatal(err)
	}
	requests, _ := os.ReadFile(filepath.Join(directory, "requests"))
	if string(requests) != "home\n" {
		t.Fatalf("helper got %q", requests)
	}
	if _, err := os.Stat(filepath.Join(directory, "input")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("home went through adb input")
	}
}

func TestAndroidHelperStartFailure(t *testing.T) {
	lock, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	fakeADB(t, `echo "UiAutomationService already registered" >&2
exit 1`)
	_, err = New("emulator-5554", lock)
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("expected the helper's startup error, got %v", err)
	}
}

func TestReadHelperResponseRejectsBadFrames(t *testing.T) {
	for _, input := range []string{"", "nope\n", "ok 1\n", "ok 1 -1\n", "ok 1 999999999\n", "ok 1 5\nab"} {
		if _, err := readHelperResponse(bufio.NewReader(strings.NewReader(input))); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestAndroidTextGoesOverStdin(t *testing.T) {
	log := filepath.Join(t.TempDir(), "requests")
	t.Setenv("NIDUS_TEST_REQUESTS", log)
	fakeADB(t, `echo "ready 1"
while read line; do
printf '%s\n' "$line" >>"$NIDUS_TEST_REQUESTS"
id=${line%% *}
printf 'ok %s 0\n' "$id"
done`)
	a := openFakeAndroid(t)
	for _, text := range []string{"दाल ₹90", ""} {
		if _, err := a.Call(context.Background(), protocol.Command{Op: "fill", X: 4, Y: 5, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	requests, err := os.ReadFile(log)
	want := "1 text 4 5 " + base64.StdEncoding.EncodeToString([]byte("दाल ₹90")) + "\n2 text 4 5 -\n"
	if err != nil || string(requests) != want {
		t.Fatalf("requests were %q, %v", requests, err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}
