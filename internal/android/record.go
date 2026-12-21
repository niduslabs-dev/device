package android

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/recorder"
)

const (
	recordDevicePrefix = "/data/local/tmp/nidus-device-record-"
	recordStopWait     = 55 * time.Second
	// recordLimit is screenrecord's own limit.
	recordLimit = 3 * time.Minute

	// These are lines of the recording scripts. No error message may contain them.
	recordStarted = "nidus-recording-started"
	// recordLimited follows recordStarted when the recording stops by itself after recordLimit.
	recordLimited = "limited"
	// recordEnded says that the recorder ended before it was told to, with its exit status.
	recordEnded = "nidus-recording-ended"
)

// recordScript runs on the device with the video's path as f. It finalizes the video when a line or
// end of input arrives. Some builds, Android 13's among them, refuse an unlimited recording. There
// it records for screenrecord's own limit and says so in the start line. The sleep lets the shell
// notice a recorder that has already ended by itself.
const recordScript = `limit=
screenrecord --time-limit 0 $f &
pid=$!
sleep 0.5
if ! kill -0 $pid 2>/dev/null; then
  limit=` + recordLimited + `
  screenrecord $f &
  pid=$!
  sleep 0.5
  kill -0 $pid 2>/dev/null || exit 1
fi
echo ` + recordStarted + ` $limit
read -r _
sleep 0
if kill -0 $pid 2>/dev/null; then
  kill -INT $pid 2>/dev/null
  wait $pid
else
  wait $pid
  echo ` + recordEnded + ` $?
fi`

// recordWrapper runs on this Mac. It records until a line or end of input arrives, then copies the
// video off the device and deletes it there, so a killed session leaves its video at the printed
// path and nothing on the device. It holds the device lock as fd 3, which adb must not inherit.
const recordWrapper = `trap '' PIPE
serial=$1 remote=$2 path=$3
adb -s "$serial" shell -T "f=$remote
$4" 3>&-
adb -s "$serial" pull "$remote" "$path.part" 3>&- </dev/null >/dev/null 2>&1 && mv -f "$path.part" "$path"
saved=$?
rm -f "$path.part"
adb -s "$serial" shell "rm -f $remote" 3>&- </dev/null
exit $saved`

// startRecording returns a note for the person when the recording is limited.
func (a *androidBackend) startRecording(ctx context.Context, path string) (string, error) {
	if a.recording != nil {
		return "", fmt.Errorf("already recording to %s. Run record stop first", a.recordPath)
	}
	// The ADB server outlives the recorder, so it must not start as one of its children.
	if _, err := a.run(ctx, "get-state"); err != nil {
		return "", err
	}
	if a.phone {
		blocked, err := a.screenrecordBlocked(ctx)
		if err != nil {
			return "", err
		}
		if blocked {
			return "", a.startScrcpy(ctx, path)
		}
	}
	remote := recordDevicePrefix + strings.ToLower(rand.Text()) + ".mp4"
	script := recordScript
	if a.phone {
		script = phoneRecordScript
	}
	command := exec.Command("/bin/sh", "-c", recordWrapper, "sh", a.serial, remote, path, script)
	command.ExtraFiles = []*os.File{a.lock}
	began := time.Now()
	recording, err := recorder.Start(ctx, command, recordStarted)
	if err != nil {
		return "", err
	}
	a.recording, a.recordPath, a.recordEnds = recording, path, time.Time{}
	if strings.HasSuffix(recording.Started, recordStarted+" "+recordLimited) {
		a.recordEnds = began.Add(recordLimit)
		return "This device limits recordings: it stops by itself after 3 minutes.", nil
	}
	return "", nil
}

func (a *androidBackend) stopRecording() (protocol.Result, error) {
	if a.recording == nil {
		return protocol.Result{}, errors.New("nothing is being recorded. Run record start first")
	}
	recording, path, ends := a.recording, a.recordPath, a.recordEnds
	a.recording, a.recordPath, a.recordEnds = nil, "", time.Time{}
	if err := recording.Stop(recordStopWait); err != nil {
		return protocol.Result{}, err
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		return protocol.Result{}, errors.New("the device wrote no video")
	}
	result := protocol.Result{Path: path}
	if !recording.Said(recordEnded) {
		return result, nil
	}
	if recording.Said(recordEnded + " 0") {
		result.Note = "The recording ended by itself before record stop."
		if !ends.IsZero() && time.Now().After(ends) {
			result.Note = "The recording stopped by itself at this device's limit of 3 minutes."
		}
		return result, nil
	}
	if !finishedVideo(path) {
		return protocol.Result{}, fmt.Errorf("the recorder ended by itself before record stop and did not finish the video. What it wrote is in %s", path)
	}
	result.Note = "The recording ended by itself before record stop."
	return result, nil
}

// finishedVideo reports whether an mp4 has its index, which a recorder writes when it finishes.
func finishedVideo(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && bytes.Contains(data, []byte("moov"))
}
