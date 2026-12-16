package android

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/recorder"
)

const (
	recordDevicePath = "/data/local/tmp/nidus-device-record.mp4"
	recordStopWait   = 20 * time.Second
	recordPullLimit  = 40 * time.Second
)

// recordScript runs on the device. A line saying keep finalizes the video for pulling. End of
// input, which is what a killed session leaves, stops the recorder and deletes the video.
const recordScript = `f=` + recordDevicePath + `
screenrecord --time-limit 0 $f &
pid=$!
sleep 0.5
kill -0 $pid 2>/dev/null || exit 1
echo recording
read -r how
kill -INT $pid 2>/dev/null
wait $pid
[ "$how" = keep ] || rm -f $f`

func (a *androidBackend) startRecording(ctx context.Context, path string) error {
	if a.recording != nil {
		return fmt.Errorf("already recording to %s. Run record stop first", a.recordPath)
	}
	// This adb process holds the device lock until the recorder on the device has exited.
	command := exec.Command("adb", "-s", a.serial, "shell", "-T", recordScript)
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
	ctx, cancel := context.WithTimeout(context.Background(), recordPullLimit)
	defer cancel()
	_, pullErr := a.run(ctx, "pull", recordDevicePath, path)
	_, removeErr := a.run(ctx, "shell", "rm", "-f", recordDevicePath)
	if pullErr != nil {
		return protocol.Result{}, fmt.Errorf("copy the recording from the device: %w", pullErr)
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		return protocol.Result{}, errors.New("the device wrote no video")
	}
	return protocol.Result{Path: path}, removeErr
}
