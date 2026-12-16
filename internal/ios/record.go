package ios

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

const recordStopWait = 30 * time.Second

// recordScript runs simctl's recorder until a line or end of input arrives, so the video is
// finalized and no recorder is left behind even if this session's process is killed. Job control
// is on because a background job would otherwise ignore the interrupt.
const recordScript = `set -m
"$@" &
pid=$!
read -r _
kill -INT $pid 2>/dev/null
n=0
while kill -0 $pid 2>/dev/null; do
  [ $n -ge 200 ] && kill -9 $pid
  n=$((n+1))
  sleep 0.1
done
wait $pid`

func (b *iosBackend) startRecording(ctx context.Context, path string) error {
	if b.recording != nil {
		return fmt.Errorf("already recording to %s. Run record stop first", b.recordPath)
	}
	command := exec.Command("/bin/sh", "-c", recordScript, "sh",
		"xcrun", "simctl", "io", b.device, "recordVideo", "--codec=h264", "--force", path)
	command.ExtraFiles = []*os.File{b.lock}
	recording, err := recorder.Start(ctx, command, "Recording started")
	if err != nil {
		return err
	}
	b.recording, b.recordPath = recording, path
	return nil
}

func (b *iosBackend) stopRecording() (protocol.Result, error) {
	if b.recording == nil {
		return protocol.Result{}, errors.New("nothing is being recorded. Run record start first")
	}
	recording, path := b.recording, b.recordPath
	b.recording, b.recordPath = nil, ""
	if err := recording.Stop(recordStopWait); err != nil {
		return protocol.Result{}, err
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		return protocol.Result{}, errors.New("the simulator wrote no video")
	}
	return protocol.Result{Path: path}, nil
}
