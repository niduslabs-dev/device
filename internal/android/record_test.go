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

// fakeAdb stands in for adb on PATH: its recorder ends with its input, and a pull writes a file.
const fakeAdb = `#!/bin/sh
echo "$3" >> "$CALLS"
case "$3" in
shell) case "$4" in -T) echo nidus-recording-started; read -r _ || true ;; *) echo "$4" >> "$CALLS" ;; esac ;;
pull) [ -z "$PULL_FAILS" ] || exit 1; printf video > "$5" ;;
esac
exit 0
`

func TestRecordingIsSavedWhenItsSessionGoesAway(t *testing.T) {
	for _, test := range []struct {
		name, input string
		pullFails   string
	}{
		{name: "stopped", input: "keep\n"},
		{name: "session killed", input: ""},
		{name: "device gone", input: "", pullFails: "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(fakeAdb), 0700); err != nil {
				t.Fatal(err)
			}
			path, calls := filepath.Join(dir, "a video.mp4"), filepath.Join(dir, "calls")
			command := exec.Command("/bin/sh", "-c", recordWrapper, "sh", "emulator-5554", "/remote.mp4", path, recordScript)
			command.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin", "CALLS="+calls, "PULL_FAILS="+test.pullFails)
			command.Stdin = strings.NewReader(test.input)
			err := command.Run()
			data, readErr := os.ReadFile(path)
			if test.pullFails != "" {
				if err == nil || readErr == nil {
					t.Fatalf("run = %v, video = %q", err, data)
				}
			} else if err != nil || string(data) != "video" {
				t.Fatalf("run = %v, video = %q", err, data)
			}
			if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
				t.Fatal("a partial copy was left behind")
			}
			recorded, _ := os.ReadFile(calls)
			if !strings.Contains(string(recorded), "rm -f /remote.mp4") {
				t.Fatalf("the video was not deleted from the device:\n%s", recorded)
			}
		})
	}
}

// Android 13's screenrecord refuses --time-limit 0.
func TestRecordingWithoutAnUnlimitedTimeLimit(t *testing.T) {
	const fake = `#!/bin/sh
[ "$1" = --time-limit ] && { echo "Time limit 0s outside acceptable range [1,180]"; exit 2; }
trap 'echo video > "$1"; exit 0' INT TERM
while :; do sleep 0.05; done
`
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "screenrecord"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"emulator": recordScript, "phone": phoneRecordScript} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			// The host's sh starts background commands with SIGINT ignored, unlike Android's.
			script := strings.ReplaceAll(script, "kill -INT", "kill -TERM")
			command := exec.CommandContext(ctx, "/bin/sh", "-c", "f="+filepath.Join(directory, name)+"\n"+script)
			command.Env = append(os.Environ(), "PATH="+directory+":"+os.Getenv("PATH"))
			command.Stdin = strings.NewReader("stop\n")
			command.WaitDelay = time.Second
			output, err := command.CombinedOutput()
			if err != nil || !strings.Contains(string(output), "\n"+recordStarted+" "+recordLimited+"\n") {
				t.Fatalf("output = %q, %v", output, err)
			}
			if data, err := os.ReadFile(filepath.Join(directory, name)); err != nil || string(data) != "video\n" {
				t.Fatalf("video = %q, %v", data, err)
			}
		})
	}
}

// limitedAndroid is a fake emulator whose adb runs the recording script on this computer with a
// screenrecord that refuses to record without a limit and ends as body says.
func limitedAndroid(t *testing.T, body string) *androidBackend {
	t.Helper()
	directory := t.TempDir()
	adb := `#!/bin/sh
[ "$1" = start-server ] && exit 0
case "$3 $4" in
"shell -T") case "$5" in *screenrecord*) exec sh -c "$(printf '%s' "$5" | sed '1s#=.*#='"$FAKE"'/device.mp4#; s/kill -INT/kill -TERM/')" ;; esac ;;
"pull "*) exec cp "$FAKE/device.mp4" "$5" ;;
*) exit 0 ;;
esac
echo "ready 1"
exec cat >/dev/null
`
	screenrecord := `#!/bin/sh
[ "$1" = --time-limit ] && { echo "Time limit 0s outside acceptable range [1,180]"; exit 2; }
trap 'printf "ftyp moov" > "$1"; exit 0' TERM
` + body + "\n"
	for name, content := range map[string]string{"adb": adb, "screenrecord": screenrecord} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", directory+":/usr/bin:/bin")
	t.Setenv("FAKE", directory)
	return openFakeAndroid(t)
}

func TestRecordingSaysWhenItEndedByItself(t *testing.T) {
	const byItself = "The recording ended by itself before record stop."
	for _, test := range []struct {
		name, body    string
		limitReached  bool
		note, failure string
	}{
		{name: "stopped by record stop", body: "while :; do sleep 0.05; done"},
		{name: "stopped by record stop after the limit's time", body: "while :; do sleep 0.05; done", limitReached: true},
		{name: "limit", body: `sleep 0.8; printf "ftyp moov" > "$1"; exit 0`, limitReached: true, note: "The recording stopped by itself at this device's limit of 3 minutes."},
		{name: "ended before the limit", body: `sleep 0.8; printf "ftyp moov" > "$1"; exit 0`, note: byItself},
		{name: "failed with a good video", body: `sleep 0.8; printf "ftyp moov" > "$1"; exit 1`, limitReached: true, note: byItself},
		{name: "failed with a broken video", body: `sleep 0.8; printf ftyp > "$1"; exit 1`, failure: "did not finish the video"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := limitedAndroid(t, test.body)
			path := filepath.Join(t.TempDir(), "v.mp4")
			started, err := a.Call(context.Background(), protocol.Command{Op: "record-start", Path: path})
			if err != nil || !strings.Contains(started.Note, "stops by itself after 3 minutes") {
				t.Fatalf("%+v, %v", started, err)
			}
			if test.limitReached {
				a.recordEnds = time.Now()
			}
			time.Sleep(700 * time.Millisecond)
			result, err := a.Call(context.Background(), protocol.Command{Op: "record-stop"})
			if test.failure != "" {
				if err == nil || !strings.Contains(err.Error(), test.failure) {
					t.Fatalf("%+v, %v", result, err)
				}
				return
			}
			if err != nil || result.Path != path || result.Note != test.note {
				t.Fatalf("%+v, %v", result, err)
			}
		})
	}
}

// The recorder takes any line with the start sign in it as a start.
func TestRecordingSignsAreInOneLineEach(t *testing.T) {
	for _, sign := range []string{recordStarted, recordEnded} {
		if strings.Count(phoneRecordScript, sign) != 1 {
			t.Errorf("%s is in more than one line", sign)
		}
	}
}
