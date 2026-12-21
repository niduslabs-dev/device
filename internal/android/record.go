package android

import (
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
)

// recordScript runs on the device with the video's path as f. It finalizes the video when a line or
// end of input arrives. Android 13 refuses an unlimited recording, so there it records for
// screenrecord's own limit of 3 minutes.
const recordScript = `screenrecord --time-limit 0 $f &
pid=$!
sleep 0.5
if ! kill -0 $pid 2>/dev/null; then
  screenrecord $f &
  pid=$!
  sleep 0.5
  kill -0 $pid 2>/dev/null || exit 1
fi
echo recording
read -r _
kill -INT $pid 2>/dev/null
wait $pid`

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

func (a *androidBackend) startRecording(ctx context.Context, path string) error {
	if a.recording != nil {
		return fmt.Errorf("already recording to %s. Run record stop first", a.recordPath)
	}
	// The ADB server outlives the recorder, so it must not start as one of its children.
	if _, err := a.run(ctx, "get-state"); err != nil {
		return err
	}
	if a.phone {
		blocked, err := a.screenrecordBlocked(ctx)
		if err != nil {
			return err
		}
		if blocked {
			return a.startScrcpy(ctx, path)
		}
	}
	remote := recordDevicePrefix + strings.ToLower(rand.Text()) + ".mp4"
	script := recordScript
	if a.phone {
		script = phoneRecordScript
	}
	command := exec.Command("/bin/sh", "-c", recordWrapper, "sh", a.serial, remote, path, script)
	command.ExtraFiles = []*os.File{a.lock}
	recording, err := recorder.Start(ctx, command, "recording")
	if err != nil {
		return err
	}
	a.recording, a.recordPath = recording, path
	return nil
}

func (a *androidBackend) stopRecording() (protocol.Result, error) {
	if a.recording == nil {
		return protocol.Result{}, errors.New("nothing is being recorded. Run record start first")
	}
	recording, path := a.recording, a.recordPath
	a.recording, a.recordPath = nil, ""
	if err := recording.Stop(recordStopWait); err != nil {
		return protocol.Result{}, err
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		return protocol.Result{}, errors.New("the device wrote no video")
	}
	return protocol.Result{Path: path}, nil
}
