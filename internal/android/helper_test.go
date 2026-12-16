package android

import (
	"bufio"
	"context"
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
		want := protocol.Element{Label: label, Role: "android.widget.TextView", X: 10, Y: 20, Width: 100, Height: 50}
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
		if _, err := a.Call(context.Background(), protocol.Command{Op: op}); !errors.Is(err, errHelperStopped) {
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

func TestAndroidHelperStartFailure(t *testing.T) {
	fakeADB(t, `echo "UiAutomationService already registered" >&2
exit 1`)
	_, err := New("emulator-5554", nil)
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
