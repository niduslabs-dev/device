package recorder

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestStopLetsTheRecorderFinalize(t *testing.T) {
	file := filepath.Join(t.TempDir(), "video")
	command := exec.Command("/bin/sh", "-c", `echo started; read -r how; echo "$how" > "$1"`, "sh", file)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recording, err := Start(ctx, command, "started")
	if err != nil {
		t.Fatal(err)
	}
	if err := recording.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep\n" {
		t.Fatalf("file = %q, %v", data, err)
	}
}

func TestARecorderThatFailsToStartSaysWhy(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", `echo no display; exit 1`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Start(ctx, command, "started"); err == nil || err.Error() != "the recorder exited before it started: no display" {
		t.Fatalf("err = %v", err)
	}
}

func TestTheRecorderSeesItsOwnerGoAway(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", `echo started; read -r how || exit 7`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recording, err := Start(ctx, command, "started")
	if err != nil {
		t.Fatal(err)
	}
	// Closing the pipe is what the owner's death does to it.
	recording.stdin.Close()
	select {
	case <-recording.exited:
		if command.ProcessState.ExitCode() != 7 {
			t.Fatalf("exit code = %d", command.ProcessState.ExitCode())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the recorder kept running")
	}
}
