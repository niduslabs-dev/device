package ios

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestIOSRecoveryKeepsMarkerUntilRemovalIsVerified(t *testing.T) {
	directory := t.TempDir()
	lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	marker := lock.Name() + ".ios"
	if err := os.Mkdir(marker, 0700); err != nil {
		t.Fatal(err)
	}
	xcrun := filepath.Join(directory, "xcrun")
	if err := os.WriteFile(xcrun, []byte("#!/bin/sh\n[ \"$2\" = uninstall ]\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	if _, err := New("test-device", lock); err == nil {
		t.Fatal("recovery succeeded without an app inventory")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("recovery removed its marker: %v", err)
	}
}

func TestHomeIsSentToTheRunner(t *testing.T) {
	ours, runner := net.Pipe()
	defer ours.Close()
	backend := &iosBackend{conn: ours, replies: make(chan iosReply, 1), stopped: make(chan struct{})}
	sent := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(runner).ReadBytes('\n')
		var command struct {
			ID int    `json:"id"`
			Op string `json:"op"`
		}
		json.Unmarshal(line, &command)
		sent <- command.Op
		backend.replies <- iosReply{ID: command.ID}
	}()
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "home"}); err != nil {
		t.Fatal(err)
	}
	if op := <-sent; op != "home" {
		t.Fatalf("the runner got %q", op)
	}
}

func TestMightReact(t *testing.T) {
	screen := []protocol.Element{
		{Role: "navigation-bar", Width: 400, Height: 100},
		{Role: "text", X: 20, Y: 40, Width: 100, Height: 30},
		{Role: "button", Y: 200, Width: 400, Height: 50},
		{Role: "text", X: 20, Y: 210, Width: 100, Height: 30},
		{Role: "other", Y: 300, Width: 400, Height: 50},
	}
	for _, test := range []struct {
		name string
		x, y int
		want bool
	}{
		{"title", 50, 50, false},
		{"empty space", 390, 700, false},
		{"button", 300, 220, true},
		{"text inside a button", 50, 220, true},
		{"unknown role", 50, 320, true},
	} {
		if got := mightReact(screen, test.x, test.y); got != test.want {
			t.Errorf("%s: got %v", test.name, got)
		}
	}
	if !mightReact(nil, 1, 1) {
		t.Error("a screen that was never read cannot make a tap inert")
	}
}

func TestDeclaresScheme(t *testing.T) {
	types := []byte(`[{"CFBundleURLName":"x"},{"CFBundleURLSchemes":["Splito","exp+splito"]}]`)
	for scheme, want := range map[string]bool{"splito": true, "exp+splito": true, "other": false} {
		if declaresScheme(types, scheme) != want {
			t.Fatalf("%s: want %v", scheme, want)
		}
	}
}

func TestIsRunning(t *testing.T) {
	listed := []byte("PID\tStatus\tLabel\n812\t0\tUIKitApplication:com.example.app[1a2b][rb-legacy]\n-\t0\tUIKitApplication:com.example.idle[3c4d][rb-legacy]\n")
	for bundle, want := range map[string]bool{"com.example.app": true, "com.example.idle": false, "com.example": false} {
		if isRunning(listed, bundle) != want {
			t.Errorf("isRunning(%q) = %v", bundle, !want)
		}
	}
}
