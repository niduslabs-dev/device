package ios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	iosRunnerBundle      = "dev.niduslabs.device.runner.xctrunner"
	iosPollInterval      = 25 * time.Millisecond
	iosHeartbeatInterval = 500 * time.Millisecond
	iosStopTimeout       = 8 * time.Second
	iosReadyTimeout      = 60 * time.Second
	iosLogTailLines      = 6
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
	if err := session.start(); err != nil {
		if errors.Is(err, errAttemptAlive) {
			return nil, err
		}
		return nil, errors.Join(err, os.RemoveAll(session.reservation))
	}
	return session, nil
}

// start launches the runner and returns once it accepts requests. The embedded runner is tried
// first, then one built on this Mac.
func (b *iosBackend) start() error {
	if archive, ok := prebuiltRunner(); ok {
		err := b.attempt(func(directory string) error { return unpackRunner(archive, directory) })
		if err == nil || errors.Is(err, errAttemptAlive) {
			return err
		}
	}
	cached, err := cachedRunner()
	if err != nil {
		return err
	}
	err = b.attempt(func(directory string) error { return os.CopyFS(directory, os.DirFS(cached)) })
	if err != nil && !errors.Is(err, errAttemptAlive) {
		// A cached build that cannot start is rebuilt next time.
		err = errors.Join(err, os.RemoveAll(cached))
	}
	return err
}

var errAttemptAlive = errors.New("the failed iOS runner could not be stopped and may still act on the device")

// attempt starts test-without-building on the products that install writes. When it returns an
// error other than errAttemptAlive, the runner has exited and is uninstalled.
func (b *iosBackend) attempt(install func(directory string) error) error {
	dir, err := os.MkdirTemp(b.reservation, "session-")
	if err != nil {
		return err
	}
	b.dir = dir
	b.stopped, b.stopHeartbeat = make(chan struct{}), make(chan struct{})
	products := filepath.Join(dir, "products")
	if err := os.Mkdir(products, 0700); err != nil {
		return err
	}
	if err := install(products); err != nil {
		return err
	}
	runs, err := filepath.Glob(filepath.Join(products, "*.xctestrun"))
	if err != nil || len(runs) != 1 {
		return errors.New("iOS runner products have no single xctestrun file")
	}
	heartbeat := filepath.Join(dir, "heartbeat")
	if err := os.WriteFile(heartbeat, nil, 0600); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(dir, "xcodebuild.log"))
	if err != nil {
		return err
	}
	command := exec.Command("xcodebuild", "test-without-building",
		"-xctestrun", runs[0],
		"-destination", "platform=iOS Simulator,id="+b.device,
		"-derivedDataPath", filepath.Join(dir, "derived"),
		"-parallel-testing-enabled", "NO", "-test-timeouts-enabled", "NO")
	command.Env = iosEnvironment("TEST_RUNNER_NIDUS_DEVICE_IPC=" + dir)
	command.Stdout, command.Stderr = log, log
	command.ExtraFiles = []*os.File{b.lock}
	// Terminal signals go to the owning process, which stops the runner in order.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = command.Start()
	log.Close()
	if err != nil {
		return fmt.Errorf("start iOS XCTest runner: %w", err)
	}
	stopped, stopHeartbeat := b.stopped, b.stopHeartbeat
	go func() {
		b.exitErr = command.Wait()
		close(stopped)
	}()
	go func() {
		ticker := time.NewTicker(iosHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				now := time.Now()
				if err := os.Chtimes(heartbeat, now, now); err != nil {
					return
				}
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), iosReadyTimeout)
	defer cancel()
	_, readyErr := b.waitForFile(ctx, filepath.Join(dir, "ready"))
	if readyErr == nil {
		return nil
	}
	if errors.Is(readyErr, context.DeadlineExceeded) {
		readyErr = fmt.Errorf("iOS XCTest runner was not ready after %s", iosReadyTimeout)
	}
	if detail := logTail(filepath.Join(dir, "xcodebuild.log")); detail != "" {
		readyErr = fmt.Errorf("%w\n%s", readyErr, detail)
	}
	close(stopHeartbeat)
	os.WriteFile(filepath.Join(dir, "stop"), nil, 0600)
	select {
	case <-stopped:
	case <-time.After(iosStopTimeout):
		command.Process.Kill()
		select {
		case <-stopped:
		case <-time.After(iosStopTimeout):
			return errors.Join(readyErr, errAttemptAlive)
		}
	}
	// Killing xcodebuild leaves the app on the simulator running. Uninstalling ends it.
	if err := b.uninstallRunner(); err != nil {
		return errors.Join(readyErr, err, errAttemptAlive)
	}
	return errors.Join(readyErr, os.RemoveAll(dir))
}

func logTail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.Join(lines[max(0, len(lines)-iosLogTailLines):], "\n")
}

func iosEnvironment(extra ...string) []string {
	var environment []string
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		switch name {
		case "CC", "CXX", "CPPFLAGS", "LDFLAGS", "LIBRARY_PATH", "TEST_RUNNER_NIDUS_DEVICE_IPC":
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
	return append(environment, extra...)
}

func (b *iosBackend) Call(ctx context.Context, request protocol.Command) (protocol.Result, error) {
	if request.Op == "screenshot" {
		output, err := b.simctl(ctx, "io", b.device, "screenshot", request.Path).CombinedOutput()
		if err != nil {
			return protocol.Result{}, fmt.Errorf("iOS screenshot: %w: %s", err, strings.TrimSpace(string(output)))
		}
		return protocol.Result{Path: request.Path}, nil
	}
	if b.aborted {
		return protocol.Result{}, fmt.Errorf("the iOS runner timed out on an earlier action; %w", protocol.ErrBackendStopped)
	}
	if request.Op == "open" {
		if request.App == "" || strings.HasPrefix(request.App, "-") {
			return protocol.Result{}, fmt.Errorf("%w: open takes a bundle id, such as com.apple.Preferences", protocol.ErrNotSent)
		}
		err := b.simctl(ctx, "get_app_container", b.device, request.App, "app").Run()
		if err != nil {
			if ctx.Err() != nil {
				return protocol.Result{}, ctx.Err()
			}
			return protocol.Result{}, fmt.Errorf("%w: app %q is not installed on simulator %s", protocol.ErrNotSent, request.App, b.device)
		}
	}
	if _, err := b.waitForFile(ctx, filepath.Join(b.dir, "ready")); err != nil {
		return protocol.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return protocol.Result{}, err
	}
	payload, err := json.Marshal(request)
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
		Error   string `json:"error"`
		NotSent bool   `json:"not_sent"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return protocol.Result{}, fmt.Errorf("decode iOS XCTest response: %w", err)
	}
	if reply.Error != "" {
		if reply.NotSent {
			return protocol.Result{}, fmt.Errorf("%w: %s", protocol.ErrNotSent, reply.Error)
		}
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
	if err := b.uninstallRunner(); err != nil {
		return err
	}
	return os.RemoveAll(b.reservation)
}

func (b *iosBackend) uninstallRunner() error {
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
	return nil
}
