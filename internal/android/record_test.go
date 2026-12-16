package android

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAdb stands in for adb on PATH: its recorder ends with its input, and a pull writes a file.
const fakeAdb = `#!/bin/sh
echo "$3" >> "$CALLS"
case "$3" in
shell) case "$4" in -T) echo recording; read -r _ || true ;; *) echo "$4" >> "$CALLS" ;; esac ;;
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
