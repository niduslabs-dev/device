package ios

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

// fakeRunner answers every command sent to the backend and reports its operation.
func fakeRunner(t *testing.T) (*iosBackend, <-chan string) {
	ours, runner := net.Pipe()
	t.Cleanup(func() { ours.Close() })
	backend := &iosBackend{conn: ours, replies: make(chan iosReply, 1), stopped: make(chan struct{})}
	sent := make(chan string, 16)
	go func() {
		lines := bufio.NewReader(runner)
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return
			}
			var command struct {
				ID int    `json:"id"`
				Op string `json:"op"`
			}
			json.Unmarshal(line, &command)
			sent <- command.Op
			backend.replies <- iosReply{ID: command.ID}
		}
	}()
	return backend, sent
}

func TestHomeIsSentToTheRunner(t *testing.T) {
	backend, sent := fakeRunner(t)
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "home"}); err != nil {
		t.Fatal(err)
	}
	if op := <-sent; op != "home" {
		t.Fatalf("the runner got %q", op)
	}
}

func TestHomeScreenRefusesTouchesUntilOpen(t *testing.T) {
	backend, sent := fakeRunner(t)
	call := func(op string) error {
		_, err := backend.Call(context.Background(), protocol.Command{Op: op, App: "com.apple.Preferences", X: 10, Y: 10})
		return err
	}
	if err := call("home"); err != nil {
		t.Fatal(err)
	}
	<-sent
	for _, op := range []string{"tap", "hold", "fill"} {
		if err := call(op); !errors.Is(err, protocol.ErrNotSent) || !strings.Contains(err.Error(), "this is the home screen") {
			t.Errorf("%s: %v", op, err)
		}
	}
	for _, op := range []string{"snapshot", "scroll", "swipe", "home"} {
		if err := call(op); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if got := <-sent; got != op {
			t.Fatalf("sent %q for %s", got, op)
		}
	}
	backend.screen = []protocol.Element{{Role: "system-dialog", Label: "Allow?"}}
	if err := call("tap"); err != nil {
		t.Fatalf("tap on a system dialog: %v", err)
	}
	<-sent
	backend.screen = nil
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "xcrun"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	if err := call("open"); err != nil {
		t.Fatal(err)
	}
	<-sent
	if err := call("tap"); err != nil {
		t.Fatalf("tap after open: %v", err)
	}
	<-sent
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

func TestMeasuredTapIsRefusedBeforeTheRunner(t *testing.T) {
	// A backend with no runner would fail differently if it tried to send anything.
	if _, err := new(iosBackend).Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 1, Frames: true}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestAScrollWithPointsGoesToTheRunnerAsASwipe(t *testing.T) {
	points := protocol.Command{X: 200, Y: 480, X2: 200, Y2: 130}
	for _, test := range []struct{ op, direction, wantOp, wantDirection string }{
		{"scroll", "down", "swipe", "up"},
		{"scroll", "up", "swipe", "down"},
		{"swipe", "down", "swipe", "down"},
	} {
		command := points
		command.Op, command.Direction = test.op, test.direction
		want := points
		want.Op, want.Direction = test.wantOp, test.wantDirection
		if got := forRunner(command); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	plain := protocol.Command{Op: "scroll", Direction: "down"}
	if got := forRunner(plain); !reflect.DeepEqual(got, plain) {
		t.Fatalf("a scroll without points became %+v", got)
	}
	backend, sent := fakeRunner(t)
	points.Op, points.Direction = "scroll", "up"
	result, err := backend.Call(context.Background(), points)
	if op := <-sent; err != nil || !result.Inert || op != "swipe" {
		t.Fatalf("sent %s, %+v, %v", op, result, err)
	}
}
