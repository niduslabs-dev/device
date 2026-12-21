package android

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/recorder"
)

const (
	// scrcpyMajor and scrcpyMinor are the first scrcpy with every flag in scrcpyWrapper.
	// --no-window is the newest of them.
	scrcpyMajor, scrcpyMinor = 2, 5
	// scrcpyStarted is a line that no error message contains.
	scrcpyStarted        = "nidus-scrcpy-started"
	scrcpyVersionTimeout = 5 * time.Second
	scrcpyLinuxGuide     = "https://github.com/Genymobile/scrcpy/blob/master/doc/linux.md"
)

// screenrecordProbe prints the exit status of a screenrecord that only prints its help. The shell
// answers 126 or 127 itself when it can't execute a command.
const screenrecordProbe = `screenrecord --help >/dev/null 2>&1; echo $?`

// scrcpyWrapper runs on this computer and records a phone with scrcpy until a line or end of input
// arrives. The recording is moved to its path only once it is finalized. scrcpy holds back its log
// when it isn't writing to a terminal, so the file having content is what shows that it records.
// It gets SIGTERM, which it handles like SIGINT, because a shell without job control starts
// background commands with SIGINT ignored. This shell holds the device lock as fd 3. scrcpy must
// not, because it runs adb start-server.
const scrcpyWrapper = `trap '' PIPE
scrcpy=$1 serial=$2 path=$3
part=$path.part
rm -f "$part"
"$scrcpy" -s "$serial" --no-playback --no-window --no-audio --no-control --record-format=mp4 --record="$part" 3>&- </dev/null &
pid=$!
stop() {
  kill -TERM $pid 2>/dev/null
  n=0
  while kill -0 $pid 2>/dev/null; do
    [ $n -ge 200 ] && kill -9 $pid 2>/dev/null
    n=$((n+1))
    sleep 0.1 3>&-
  done
  wait $pid
}
n=0
until [ -s "$part" ]; do
  if ! kill -0 $pid 2>/dev/null; then
    rm -f "$part"
    exit 1
  fi
  if [ $n -ge 150 ]; then
    stop
    rm -f "$part"
    echo "scrcpy did not start recording in time"
    exit 1
  fi
  n=$((n+1))
  sleep 0.1 3>&-
done
echo ` + scrcpyStarted + `
read -r _
sleep 0 3>&-
ended=
kill -0 $pid 2>/dev/null || ended=1
stop
status=$?
if ! LC_ALL=C grep -q moov "$part"; then
  rm -f "$part"
  echo "scrcpy did not finish the video"
  exit 1
fi
mv -f "$part" "$path" || exit 1
[ -z "$ended" ] || echo "` + recordEnded + ` $status"
exit 0`

// screenrecordBlocked reports whether the phone doesn't let adb's shell run screenrecord at all.
func (a *androidBackend) screenrecordBlocked(ctx context.Context) (bool, error) {
	output, err := a.run(ctx, "shell", screenrecordProbe)
	if err != nil {
		return false, err
	}
	status := strings.TrimSpace(string(output))
	return status == "126" || status == "127", nil
}

func (a *androidBackend) startScrcpy(ctx context.Context, path string) error {
	scrcpy, err := findScrcpy(ctx)
	if err != nil {
		return err
	}
	command := exec.Command("/bin/sh", "-c", scrcpyWrapper, "sh", scrcpy, a.serial, path)
	command.ExtraFiles = []*os.File{a.lock}
	recording, err := recorder.Start(ctx, command, scrcpyStarted)
	if err != nil {
		return err
	}
	a.recording, a.recordPath = recording, path
	return nil
}

func findScrcpy(ctx context.Context) (string, error) {
	path, err := exec.LookPath("scrcpy")
	if err != nil {
		return "", errors.New(scrcpyMissing(runtime.GOOS))
	}
	ctx, cancel := context.WithTimeout(ctx, scrcpyVersionTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, path, "--version")
	command.WaitDelay = time.Second
	// A version that can't be read is left for scrcpy itself to accept or explain.
	output, _ := command.Output()
	if version, old := oldScrcpy(string(output)); old {
		return "", fmt.Errorf("this phone blocks Android's screen recorder, and recording it needs scrcpy %d.%d or newer. The one installed is %s. Update scrcpy, then try again",
			scrcpyMajor, scrcpyMinor, version)
	}
	return path, nil
}

func scrcpyMissing(goos string) string {
	message := "this phone blocks Android's screen recorder. Install scrcpy to record it: "
	if goos == "darwin" {
		return message + "brew install scrcpy"
	}
	return message + scrcpyLinuxGuide
}

var scrcpyVersion = regexp.MustCompile(`(?m)^scrcpy v?((\d+)\.(\d+)\S*)`)

// oldScrcpy reads the version from scrcpy --version and reports whether it lacks a flag we pass.
func oldScrcpy(output string) (version string, old bool) {
	match := scrcpyVersion.FindStringSubmatch(output)
	if match == nil {
		return "", false
	}
	major, _ := strconv.Atoi(match[2])
	minor, _ := strconv.Atoi(match[3])
	return match[1], major < scrcpyMajor || major == scrcpyMajor && minor < scrcpyMinor
}
