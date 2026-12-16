package ios

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

//go:embed apple
var iosProject embed.FS

const (
	iosRunnerBundle      = "dev.niduslabs.device.runner.xctrunner"
	iosPollInterval      = 25 * time.Millisecond
	iosHeartbeatInterval = 500 * time.Millisecond
	iosStopTimeout       = 8 * time.Second
)

type iosBackend struct {
	device        string
	lock          *os.File
	reservation   string
	dir           string
	stopped       chan struct{}
	stopHeartbeat chan struct{}
	exitErr       error
	sequence      int
	aborted       bool
}

func New(device string, lock *os.File) (protocol.Backend, error) {
	session := &iosBackend{
		device: device, lock: lock, reservation: lock.Name() + ".ios",
		stopped: make(chan struct{}), stopHeartbeat: make(chan struct{}),
	}
	if _, err := os.Stat(session.reservation); err == nil {
		if err := session.removeRunner(); err != nil {
			return nil, fmt.Errorf("recover previous iOS XCTest session: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.Mkdir(session.reservation, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(session.reservation, "session-")
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(session.reservation))
	}
	session.dir = dir
	if err := session.start(); err != nil {
		return nil, errors.Join(err, os.RemoveAll(session.reservation))
	}
	return session, nil
}

func (b *iosBackend) start() error {
	err := fs.WalkDir(iosProject, "apple", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(b.dir, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.Mkdir(target, 0700)
		}
		data, err := iosProject.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
	if err != nil {
		return err
	}
	heartbeat := filepath.Join(b.dir, "heartbeat")
	if err := os.WriteFile(heartbeat, nil, 0600); err != nil {
		return err
	}

	log, err := os.Create(filepath.Join(b.dir, "xcodebuild.log"))
	if err != nil {
		return err
	}
	command := exec.Command("xcodebuild", "test",
		"-project", filepath.Join(b.dir, "apple", "NidusDevice.xcodeproj"),
		"-scheme", "NidusDevice",
		"-destination", "platform=iOS Simulator,id="+b.device,
		"-derivedDataPath", filepath.Join(b.dir, "build"),
		"-parallel-testing-enabled", "NO", "-test-timeouts-enabled", "NO", "CODE_SIGNING_ALLOWED=NO")
	command.Env = iosBuildEnvironment(b.dir)
	command.Stdout, command.Stderr = log, log
	command.ExtraFiles = []*os.File{b.lock}
	err = command.Start()
	log.Close()
	if err != nil {
		return fmt.Errorf("start iOS XCTest runner: %w", err)
	}
	go func() {
		b.exitErr = command.Wait()
		close(b.stopped)
	}()
	go func() {
		ticker := time.NewTicker(iosHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-b.stopped:
				return
			case <-b.stopHeartbeat:
				return
			case <-ticker.C:
				now := time.Now()
				if err := os.Chtimes(heartbeat, now, now); err != nil {
					return
				}
			}
		}
	}()
	return nil
}

func iosBuildEnvironment(directory string) []string {
	var environment []string
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		switch name {
		case "CC", "CXX", "CPPFLAGS", "LDFLAGS", "LIBRARY_PATH", "NIDUS_DEVICE_TOKEN", "TEST_RUNNER_NIDUS_DEVICE_IPC":
			continue
		case "PATH":
			var paths []string
			for _, path := range filepath.SplitList(value) {
				if !strings.HasPrefix(path, "/opt/homebrew/opt/llvm") {
					paths = append(paths, path)
				}
			}
			entry = "PATH=" + strings.Join(paths, string(os.PathListSeparator))
		}
		environment = append(environment, entry)
	}
	return append(environment, "TEST_RUNNER_NIDUS_DEVICE_IPC="+directory)
}

func (b *iosBackend) Call(ctx context.Context, request protocol.Request) (protocol.Result, error) {
	if request.Op == "screenshot" {
		output, err := b.simctl(ctx, "io", b.device, "screenshot", request.Path).CombinedOutput()
		if err != nil {
			return protocol.Result{}, fmt.Errorf("iOS screenshot: %w: %s", err, strings.TrimSpace(string(output)))
		}
		return protocol.Result{Path: request.Path}, nil
	}
	if b.aborted {
		return protocol.Result{}, errors.New("the iOS XCTest session timed out and must be restarted")
	}
	if request.Op == "open" {
		if request.App == "" || strings.HasPrefix(request.App, "-") {
			return protocol.Result{}, errors.New("open requires an app bundle identifier")
		}
		err := b.simctl(ctx, "get_app_container", b.device, request.App, "app").Run()
		if err != nil {
			if ctx.Err() != nil {
				return protocol.Result{}, ctx.Err()
			}
			return protocol.Result{}, fmt.Errorf("app %q is unavailable on simulator %s", request.App, b.device)
		}
	}
	if _, err := b.waitForFile(ctx, filepath.Join(b.dir, "ready")); err != nil {
		return protocol.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return protocol.Result{}, err
	}
	payload, err := json.Marshal(struct {
		protocol.Request
		X int `json:"x"`
		Y int `json:"y"`
	}{request, request.X, request.Y})
	if err != nil {
		return protocol.Result{}, err
	}
	index := strconv.Itoa(b.sequence + 1)
	input := filepath.Join(b.dir, "request-"+index+".json")
	pending := input + ".pending"
	if err := os.WriteFile(pending, payload, 0600); err != nil {
		return protocol.Result{}, err
	}
	if err := os.Rename(pending, input); err != nil {
		return protocol.Result{}, err
	}
	b.sequence++
	response := filepath.Join(b.dir, "response-"+index+".json")
	data, err := b.waitForFile(ctx, response)
	if err != nil {
		if ctx.Err() != nil && request.Op != "snapshot" {
			// Stop accepting actions after a mutation times out. It might already be in progress.
			b.aborted = true
			os.WriteFile(filepath.Join(b.dir, "stop"), nil, 0600)
		}
		return protocol.Result{}, err
	}
	os.Remove(response)
	var reply struct {
		protocol.Result
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return protocol.Result{}, fmt.Errorf("decode iOS XCTest response: %w", err)
	}
	if reply.Error != "" {
		return protocol.Result{}, errors.New(reply.Error)
	}
	return reply.Result, nil
}

func (b *iosBackend) waitForFile(ctx context.Context, path string) ([]byte, error) {
	ticker := time.NewTicker(iosPollInterval)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(path)
		if !errors.Is(err, os.ErrNotExist) {
			return data, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-b.stopped:
			if b.exitErr == nil {
				return nil, errors.New("iOS XCTest runner ended without a response")
			}
			return nil, fmt.Errorf("iOS XCTest runner stopped: %w (log: %s)", b.exitErr, filepath.Join(b.dir, "xcodebuild.log"))
		case <-ticker.C:
		}
	}
}

func (b *iosBackend) Close() error {
	close(b.stopHeartbeat)
	stopErr := os.WriteFile(filepath.Join(b.dir, "stop"), nil, 0600)
	timer := time.NewTimer(iosStopTimeout)
	defer timer.Stop()
	select {
	case <-b.stopped:
		return errors.Join(stopErr, b.removeRunner())
	case <-timer.C:
		return errors.Join(stopErr, errors.New("iOS XCTest process did not exit and still owns the device"))
	}
}

func (b *iosBackend) simctl(ctx context.Context, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, "xcrun", append([]string{"simctl"}, args...)...)
	command.ExtraFiles = []*os.File{b.lock}
	return command
}

func (b *iosBackend) removeRunner() error {
	ctx, cancel := context.WithTimeout(context.Background(), iosStopTimeout)
	defer cancel()
	if output, err := b.simctl(ctx, "uninstall", b.device, iosRunnerBundle).CombinedOutput(); err != nil {
		return fmt.Errorf("remove iOS XCTest runner: %w: %s", err, strings.TrimSpace(string(output)))
	}
	apps, err := b.simctl(ctx, "listapps", b.device).Output()
	if err != nil {
		return fmt.Errorf("verify iOS XCTest runner removal: %w", err)
	}
	if bytes.Contains(apps, []byte(iosRunnerBundle)) {
		return errors.New("iOS XCTest runner is still installed")
	}
	return os.RemoveAll(b.reservation)
}
