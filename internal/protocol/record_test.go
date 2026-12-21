package protocol

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordStopMovesTheVideo(t *testing.T) {
	directory := t.TempDir()
	recorded := filepath.Join(directory, "temp.mp4")
	if err := os.WriteFile(recorded, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	executor := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		return Result{Path: recorded}, nil
	}}}
	ref := executor.publish(fakeScreen("Open"), printed{}, "").Elements[0].Ref
	target := filepath.Join(directory, "flow.mp4")
	response := executor.Execute(context.Background(), Request{Op: "record-stop", Path: target})
	if response.Failure != nil || response.Path != target {
		t.Fatalf("response = %+v", response)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "video" {
		t.Fatalf("target = %q, %v", data, err)
	}
	if _, ok := executor.resolve(ref); !ok {
		t.Fatal("recording dropped the refs")
	}
}

func TestRecordPassesTheDeviceNotesOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.mp4")
	executor := &Executor{Backend: fakeBackend{call: func(_ context.Context, command Command) (Result, error) {
		return Result{Path: path, Note: "about " + command.Op}, nil
	}}}
	if response := executor.Execute(context.Background(), Request{Op: "record-start", Path: path}); response.Text != "Recording to "+path+"\nabout record-start" {
		t.Fatalf("start: %+v", response)
	}
	if response := executor.Execute(context.Background(), Request{Op: "record-stop"}); response.Path != path || response.Note != "about record-stop" {
		t.Fatalf("stop: %+v", response)
	}
}
