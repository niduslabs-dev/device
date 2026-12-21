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

// fakeScrcpy records until it gets SIGTERM, then finalizes its file. SCRCPY_MODE makes it fail or
// lose its phone.
const fakeScrcpy = `#!/bin/sh
d=$(dirname "$0")
[ "$1" = --version ] && { echo "scrcpy ${SCRCPY_VERSION:-5.1} <https://github.com/Genymobile/scrcpy>"; exit 0; }
echo "$$" > "$d/scrcpy-pid"
printf '%s\n' "$*" > "$d/scrcpy-args"
if { true >&3; } 2>/dev/null; then : > "$d/leaked"; fi
for a in "$@"; do
  case $a in --record=*) file=${a#--record=} ;; esac
done
[ "$SCRCPY_MODE" = refused ] && { echo "ERROR: Could not open the encoder" >&2; exit 1; }
printf 'ftyp mdat ' > "$file"
[ "$SCRCPY_MODE" = unfinished ] && { sleep 0.5; exit 1; }
[ "$SCRCPY_MODE" = disconnected ] && { printf moov >> "$file"; sleep 0.5; exit 2; }
trap 'printf moov >> "$file"; exit 0' TERM
while :; do sleep 0.05; done
`

// openBlockedPhone reserves a fake phone whose screenrecord exits with status when it is probed.
func openBlockedPhone(t *testing.T, status string) (*androidBackend, string) {
	t.Helper()
	directory := fakePhone(t, "33", answering)
	adb := filepath.Join(directory, "adb")
	script, err := os.ReadFile(adb)
	if err != nil {
		t.Fatal(err)
	}
	// The probe is an ordinary adb shell call, which fakePhone answers before the helper script.
	probe := `case "$4" in *"screenrecord --help"*) echo ` + status + `; exit 0 ;; esac
case "$3 $4" in`
	if err := os.WriteFile(adb, []byte(strings.Replace(string(script), `case "$3 $4" in`, probe, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	return openFakePhone(t), directory
}

func addScrcpy(t *testing.T, directory string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, "scrcpy"), []byte(fakeScrcpy), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+":/usr/bin:/bin")
}

func scrcpyRunning(t *testing.T, directory string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "scrcpy-pid"))
	if err != nil {
		t.Fatal(err)
	}
	// A process that has ended but not been collected by its shell yet is in state Z.
	state, _ := exec.Command("ps", "-o", "stat=", "-p", strings.TrimSpace(string(data))).Output()
	running := strings.TrimSpace(string(state))
	return running != "" && !strings.HasPrefix(running, "Z")
}

func TestScrcpyRecordsAPhoneThatBlocksScreenrecord(t *testing.T) {
	for _, status := range []string{"126", "127"} {
		a, directory := openBlockedPhone(t, status)
		addScrcpy(t, directory)
		path := filepath.Join(t.TempDir(), "a video.mp4")
		if _, err := a.Call(context.Background(), protocol.Command{Op: "record-start", Path: path}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("an unfinished video is at the promised path")
		}
		result, err := a.Call(context.Background(), protocol.Command{Op: "record-stop"})
		if err != nil || result.Path != path {
			t.Fatalf("%+v, %v", result, err)
		}
		if data, _ := os.ReadFile(path); string(data) != "ftyp mdat moov" {
			t.Fatalf("video = %q", data)
		}
		if scrcpyRunning(t, directory) {
			t.Fatal("scrcpy is still running")
		}
		if _, err := os.Stat(filepath.Join(directory, "leaked")); !os.IsNotExist(err) {
			t.Fatal("scrcpy inherited the device lock")
		}
		args, _ := os.ReadFile(filepath.Join(directory, "scrcpy-args"))
		if !strings.HasPrefix(string(args), "-s "+phoneSerial+" --no-playback --no-window --no-audio --no-control ") {
			t.Fatalf("scrcpy got %s", args)
		}
	}
}

func TestScrcpyIsOnlyForABlockedScreenrecord(t *testing.T) {
	a, directory := openBlockedPhone(t, "1")
	addScrcpy(t, directory)
	// The recorder's own shell fails here with the message of a screenrecord that ran.
	adb := filepath.Join(directory, "adb")
	script, err := os.ReadFile(adb)
	if err != nil {
		t.Fatal(err)
	}
	failing := `case "$5" in *screenrecord*) echo "Encoder failed (err=-38)"; exit 1 ;; esac
case "$4" in *"screenrecord --help"*`
	if err := os.WriteFile(adb, []byte(strings.Replace(string(script), `case "$4" in *"screenrecord --help"*`, failing, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = a.Call(context.Background(), protocol.Command{Op: "record-start", Path: filepath.Join(t.TempDir(), "v.mp4")})
	if err == nil || !strings.Contains(err.Error(), "Encoder failed (err=-38)") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "scrcpy-pid")); !os.IsNotExist(err) {
		t.Fatal("scrcpy was used")
	}
}

func TestScrcpyMissingOrOld(t *testing.T) {
	a, directory := openBlockedPhone(t, "127")
	start := func() error {
		_, err := a.Call(context.Background(), protocol.Command{Op: "record-start", Path: filepath.Join(t.TempDir(), "v.mp4")})
		return err
	}
	if err := start(); err == nil || !strings.Contains(err.Error(), "this phone blocks Android's screen recorder. Install scrcpy to record it: ") {
		t.Fatalf("missing: %v", err)
	}
	addScrcpy(t, directory)
	t.Setenv("SCRCPY_VERSION", "2.4")
	if err := start(); err == nil || !strings.Contains(err.Error(), "needs scrcpy 2.5 or newer. The one installed is 2.4. Update scrcpy") {
		t.Fatalf("old: %v", err)
	}
	if message := scrcpyMissing("darwin"); !strings.HasSuffix(message, ": brew install scrcpy") {
		t.Fatal(message)
	}
	if message := scrcpyMissing("linux"); !strings.HasSuffix(message, ": https://github.com/Genymobile/scrcpy/blob/master/doc/linux.md") {
		t.Fatal(message)
	}
}

func TestOldScrcpy(t *testing.T) {
	for output, want := range map[string]bool{
		"scrcpy 5.1 <https://github.com/Genymobile/scrcpy>\n": false,
		"scrcpy 2.5 <x>":     false,
		"scrcpy 3.0 <x>":     false,
		"scrcpy 2.10.1 <x>":  false,
		"scrcpy 2.4 <x>":     true,
		"scrcpy v1.25 <x>":   true,
		"something else 1.0": false,
		"":                   false,
	} {
		if version, old := oldScrcpy(output); old != want {
			t.Errorf("%q: %q, %v", output, version, old)
		}
	}
}

func TestScrcpyKeepsItsOwnError(t *testing.T) {
	a, directory := openBlockedPhone(t, "127")
	addScrcpy(t, directory)
	t.Setenv("SCRCPY_MODE", "refused")
	path := filepath.Join(t.TempDir(), "v.mp4")
	_, err := a.Call(context.Background(), protocol.Command{Op: "record-start", Path: path})
	if err == nil || !strings.Contains(err.Error(), "ERROR: Could not open the encoder") || a.recording != nil {
		t.Fatalf("got %v", err)
	}
}

func TestScrcpyThatLosesItsPhoneStops(t *testing.T) {
	for _, test := range []struct {
		mode, note, message string
		video               bool
	}{
		{mode: "disconnected", note: "The recording ended by itself before record stop.", video: true},
		{mode: "unfinished", message: "scrcpy did not finish the video"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			directory := t.TempDir()
			addScrcpy(t, directory)
			path := filepath.Join(directory, "v.mp4")
			a := &androidBackend{serial: phoneSerial, phone: true}
			t.Setenv("SCRCPY_MODE", test.mode)
			lock, err := os.Create(filepath.Join(directory, "lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			a.lock = lock
			if err := a.startScrcpy(context.Background(), path); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
			if scrcpyRunning(t, directory) {
				t.Fatal("scrcpy outlived its phone")
			}
			result, err := a.stopRecording()
			if result.Note != test.note || (err == nil) != test.video || err != nil && !strings.Contains(err.Error(), test.message) {
				t.Fatalf("got %+v, %v", result, err)
			}
			if _, err := os.Stat(path); (err == nil) != test.video {
				t.Fatalf("video: %v", err)
			}
			if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
				t.Fatal("a partial video was left behind")
			}
		})
	}
}

func TestScrcpyFinishesWhenItsSessionIsKilled(t *testing.T) {
	directory := t.TempDir()
	addScrcpy(t, directory)
	path := filepath.Join(directory, "v.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Empty input is what the wrapper reads once its session's process is gone.
	command := exec.CommandContext(ctx, "/bin/sh", "-c", scrcpyWrapper, "sh", filepath.Join(directory, "scrcpy"), phoneSerial, path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if data, _ := os.ReadFile(path); string(data) != "ftyp mdat moov" || scrcpyRunning(t, directory) {
		t.Fatalf("video = %q", data)
	}
}

// The recorder takes any line with the start sign in it as a start.
func TestScrcpyFailuresDoNotLookLikeAStart(t *testing.T) {
	if strings.Count(scrcpyWrapper, scrcpyStarted) != 1 {
		t.Fatal("another line contains the start sign")
	}
}
