package android

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const phoneSerial = "R58M123ABC"

// fakePhone puts an adb on PATH for one phone. The phone is connected until a file named
// unplugged exists in the returned directory. helper is the script run as the screen helper.
func fakePhone(t *testing.T, sdk, helper string) string {
	t.Helper()
	directory := t.TempDir()
	script := `#!/bin/sh
d="` + directory + `"
[ "$1" = start-server ] && exit 0
[ -f "$d/unplugged" ] && { echo "device not found" >&2; exit 1; }
printf '%s\n' "$*" >> "$d/calls"
case "$3 $4" in
"get-state ") echo device; exit 0 ;;
"shell getprop") echo ` + sdk + `; exit 0 ;;
"shell -T") ;;
"shell cmd package resolve-activity"*) echo 'com.example.app/.Main'; exit 0 ;;
*) case "$4" in
   *resolve-activity*) echo 'priority=0'; echo 'com.example.app/.Main' ;;
   esac
   exit 0 ;;
esac
` + helper + "\n"
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	return directory
}

func openFakePhone(t *testing.T) *androidBackend {
	t.Helper()
	lock, err := os.OpenFile(filepath.Join(t.TempDir(), "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	b, err := New(phoneSerial, lock)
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

func adbCalls(t *testing.T, directory string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const answering = `echo "ready 1"
while read id op rest; do printf 'ok %s 0\n' "$id"; done`

func refusing(reason string) string {
	return `echo "ready 1"
reason="` + reason + `"
while read id op rest; do
  case $op in
  snapshot|peek) printf 'refused %s %s\n%s' "$id" "${#reason}" "$reason" ;;
  *) printf 'unsent %s %s\n%s' "$id" "${#reason}" "$reason" ;;
  esac
done`
}

func execute(a *androidBackend, request protocol.Request) protocol.Response {
	executor := protocol.Executor{Backend: a}
	return executor.Execute(context.Background(), request)
}

func TestPhoneLockedOrOffSendsNothing(t *testing.T) {
	for _, reason := range []string{"the phone is locked. Unlock it, then try again.", "the phone's screen is off. Wake and unlock the phone, then try again."} {
		directory := fakePhone(t, "36", refusing(reason))
		a := openFakePhone(t)
		apk := filepath.Join(directory, "app.apk")
		if err := os.WriteFile(apk, nil, 0600); err != nil {
			t.Fatal(err)
		}
		requests := []protocol.Request{
			{Op: "open", App: "com.example.app"},
			{Op: "open", App: "myapp://settings"},
			{Op: "relaunch", App: "com.example.app"},
			{Op: "stop", App: "com.example.app"},
			{Op: "swipe", Direction: "down"},
			{Op: "back"},
			{Op: "home"},
			{Op: "hide-keyboard"},
			{Op: "scroll", Direction: "down"},
			{Op: "swipe", Direction: "left"},
		}
		for _, request := range requests {
			response := execute(a, request)
			if response.Failure == nil || response.Failure.Code != "not_sent" || response.Failure.Message != "nothing was sent: "+reason {
				t.Fatalf("%s: got %+v, want not_sent with %q", request.Op, response.Failure, reason)
			}
		}
		for _, command := range []protocol.Command{{Op: "tap", X: 5, Y: 5}, {Op: "hold", X: 5, Y: 5}, {Op: "fill", X: 5, Y: 5, Text: "hello"}, {Op: "install", Path: apk}} {
			if _, err := a.Call(context.Background(), command); err == nil || !strings.Contains(err.Error(), "nothing was sent: "+reason) {
				t.Fatalf("%s: got %v", command.Op, err)
			}
		}
		response := execute(a, protocol.Request{Op: "see"})
		if response.Failure == nil || response.Failure.Code != "read_failed" || response.Failure.Message != reason {
			t.Fatalf("see: got %+v", response.Failure)
		}
		calls := adbCalls(t, directory)
		for _, mutation := range []string{"am start", "force-stop", "monkey", "input", " install "} {
			if strings.Contains(calls, mutation) {
				t.Fatalf("%q reached the phone while %s:\n%s", mutation, reason, calls)
			}
		}
	}
}

func TestPhoneLaunchesWithoutMonkey(t *testing.T) {
	directory := fakePhone(t, "36", answering)
	a := openFakePhone(t)
	if _, err := a.Call(context.Background(), protocol.Command{Op: "open", App: "com.example.app"}); err != nil {
		t.Fatal(err)
	}
	calls := adbCalls(t, directory)
	if !strings.Contains(calls, "am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -n 'com.example.app/.Main'") || strings.Contains(calls, "monkey") {
		t.Fatalf("unexpected launch:\n%s", calls)
	}
}

func TestPhoneModeReachesHelper(t *testing.T) {
	directory := fakePhone(t, "36", answering)
	openFakePhone(t)
	if !strings.Contains(adbCalls(t, directory), helperDevicePath+" phone\n") {
		t.Fatal("the helper was not started in phone mode")
	}
}

func TestPhoneOnAndroid13(t *testing.T) {
	fakePhone(t, "33", answering)
	openFakePhone(t)
}

func TestPhoneTooOld(t *testing.T) {
	fakePhone(t, "32", answering)
	lock, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := New(phoneSerial, lock); err == nil || !strings.Contains(err.Error(), "Android 13") {
		t.Fatalf("got %v", err)
	}
}

// saysDisconnectedOnce reports whether message says the phone is disconnected, and what to do
// about it, once.
func saysDisconnectedOnce(message string) bool {
	return strings.Contains(message, "is disconnected") && strings.Count(message, "reserve again") == 1 && !strings.Contains(message, "helper")
}

func TestPhoneUnpluggedDuringInputIsUnknown(t *testing.T) {
	directory := fakePhone(t, "36", `echo "ready 1"
read id op rest
: > "$d/unplugged"
exit 255`)
	a := openFakePhone(t)
	response := execute(a, protocol.Request{Op: "back"})
	if response.Failure == nil || response.Failure.Code != "outcome_unknown" || !strings.Contains(response.Failure.Message, "disconnected") {
		t.Fatalf("got %+v", response.Failure)
	}
	response = execute(a, protocol.Request{Op: "back"})
	if response.Failure == nil || response.Failure.Code != "backend_stopped" || !saysDisconnectedOnce(response.Failure.Message) {
		t.Fatalf("after the helper stopped: got %+v", response.Failure)
	}
	response = execute(a, protocol.Request{Op: "see"})
	if response.Failure == nil || response.Failure.Code != "backend_stopped" || !saysDisconnectedOnce(response.Failure.Message) {
		t.Fatalf("see after the helper stopped: got %+v", response.Failure)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("an unplugged phone must not fail the release: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "unplugged")); err != nil {
		t.Fatal(err)
	}
}

func TestPhoneUnpluggedBeforeOpenSendsNothing(t *testing.T) {
	directory := fakePhone(t, "36", `echo "ready 1"
while [ ! -f "$d/unplugged" ]; do /bin/sleep 0.02; done`)
	a := openFakePhone(t)
	if err := os.WriteFile(filepath.Join(directory, "unplugged"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.helper.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not exit")
	}
	response := execute(a, protocol.Request{Op: "open", App: "com.example.app"})
	if response.Failure == nil || response.Failure.Code != "backend_stopped" || !saysDisconnectedOnce(response.Failure.Message) {
		t.Fatalf("got %+v", response.Failure)
	}
}

func TestPhoneLockIsFreeAfterUnplug(t *testing.T) {
	directory := fakePhone(t, "36", `echo "ready 1"
while [ ! -f "$d/unplugged" ]; do /bin/sleep 0.02; done`)
	a := openFakePhone(t)
	path := a.lock.Name()
	if err := flock(a.lock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "unplugged"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.helper.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not exit")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a.lock.Close()
	other, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := flock(other); err != nil {
		t.Fatalf("something still holds the lock: %v", err)
	}
}

func TestPhoneReconnectClearsLeftovers(t *testing.T) {
	directory := fakePhone(t, "36", answering)
	openFakePhone(t)
	calls := adbCalls(t, directory)
	clear, push := strings.Index(calls, "grep -q nidus-device-record"), strings.Index(calls, " push ")
	if clear < 0 || push < 0 || clear > push || !strings.Contains(calls[:clear], "pidof "+helperProcess) {
		t.Fatalf("a new session must clear the old helper and recorder first:\n%s", calls)
	}
}

func TestPhoneInputRefusedHint(t *testing.T) {
	fakePhone(t, "36", `echo "ready 1"
while read id op rest; do
  body="java.lang.SecurityException: Injecting to another application requires INJECT_EVENTS permission"
  printf 'err %s %s\n%s' "$id" "${#body}" "$body"
done`)
	a := openFakePhone(t)
	_, err := a.Call(context.Background(), protocol.Command{Op: "back"})
	if err == nil || !strings.Contains(err.Error(), "USB debugging (Security settings)") {
		t.Fatalf("got %v", err)
	}
}

func TestPhoneScriptsParse(t *testing.T) {
	for _, script := range []string{phoneRecordScript, helperClearScript + "\n" + phoneRecordClearScript} {
		if output, err := exec.Command("/bin/sh", "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s\n%s", err, output, script)
		}
	}
}

func TestEmulatorIsNotAPhone(t *testing.T) {
	fakeADB(t, `echo "ready 1"
exec /bin/cat >/dev/null`)
	if a := openFakeAndroid(t); a.phone {
		t.Fatal("emulator-5554 was treated as a phone")
	}
}

func TestPhoneUnpluggedWhileRecordingReleases(t *testing.T) {
	directory := fakePhone(t, "36", `case "$5" in
*screenrecord*) echo "`+recordStarted+`"; read -r _; exit 255 ;;
esac
echo "ready 1"
while [ ! -f "$d/unplugged" ]; do /bin/sleep 0.02; done`)
	t.Setenv("PATH", directory+":/usr/bin:/bin")
	a := openFakePhone(t)
	path := filepath.Join(t.TempDir(), "video.mp4")
	if _, err := a.Call(context.Background(), protocol.Command{Op: "record-start", Path: path}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "unplugged"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.helper.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not exit")
	}
	if err := a.Close(); err != nil {
		t.Fatalf("an unplugged phone must not fail the release: %v", err)
	}
}
