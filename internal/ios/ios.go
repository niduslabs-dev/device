package ios

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/react"
	"niduslabs.dev/device/internal/recorder"
)

const (
	iosRunnerBundle      = "dev.niduslabs.device.runner.xctrunner"
	iosHeartbeatInterval = 500 * time.Millisecond
	iosStopTimeout       = 8 * time.Second
	iosReadyTimeout      = 60 * time.Second
	iosLogTailLines      = 6
	iosLogTailBytes      = 64 << 10
)

type iosBackend struct {
	device        string
	lock          *os.File
	reservation   string
	dir           string
	stopped       chan struct{}
	stopHeartbeat chan struct{}
	exitErr       error
	// disconnected is closed once the runner's connection has ended, and kill ends xcodebuild.
	disconnected chan struct{}
	kill         func()
	conn         net.Conn
	replies      chan iosReply
	sequence     int
	// disconnectedMu guards disconnected, which another goroutine reads through Stopped while a
	// restart replaces it.
	disconnectedMu sync.Mutex
	// owed is the request whose answer didn't come in time. The runner may still be working on it, so
	// nothing else is sent before that answer, or before that runner has ended.
	owed *sentRequest
	// failed is why the runner could not be started again. There is none any more then.
	failed error
	// stuckApp is set by a restart because of a read, until the next screen that is read.
	stuckApp bool
	// launch starts a runner the way that worked for the first one.
	launch func(readyTimeout time.Duration) error
	// restarting makes a start that fails return at once, and leaves the cleanup to Close.
	restarting bool
	recording  *recorder.Recording
	recordPath string
	// app is the bundle id of the app opened in this session.
	app string
	// home is set from a Home press until the next open, while the runner reads SpringBoard.
	home bool
	// appStopped is set once stop has closed the app the runner reads, until the next open or home.
	appStopped bool
	// screen is the last snapshot, which is what tap coordinates come from.
	screen []protocol.Element
	// restoreProblem is why settings an earlier session changed could not be put back at the start.
	restoreProblem error
}

type iosReply struct {
	Cold bool `json:"cold"`
	ID   int  `json:"id"`
	protocol.Result
	Height  int    `json:"height"`
	Error   string `json:"error"`
	NotSent bool   `json:"not_sent"`
	// Foreground is set by attach when the app is in front.
	Foreground bool `json:"foreground"`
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
	session.restoreProblem = session.restoreSettings(context.Background())
	if err := session.start(); err != nil {
		if errors.Is(err, errAttemptAlive) {
			return nil, err
		}
		return nil, errors.Join(err, os.RemoveAll(session.reservation))
	}
	return session, nil
}

// start launches the runner and returns once it accepts requests.
func (b *iosBackend) start() error {
	var embedded func(string) error
	if archive, ok := prebuiltRunner(); ok {
		embedded = func(directory string) error { return unpackRunner(archive, directory) }
	}
	attempt := func(install func(string) error, fallbackPaths bool) (bool, error) {
		rewritten, err := b.attempt(install, fallbackPaths, iosReadyTimeout)
		if err == nil {
			b.launch = func(readyTimeout time.Duration) error {
				_, err := b.attempt(install, fallbackPaths, readyTimeout)
				return err
			}
		}
		return rewritten, err
	}
	if err := startRunner(embedded, cachedRunner, attempt); err != nil {
		return err
	}
	b.showKeyboard()
	return nil
}

// startRunner tries the embedded runner if there is one, then one built on this Mac, both with
// fallback search paths, and last the built one with the search paths Xcode wrote. It stops at the first
// that starts, and at a failed one that may still be running.
func startRunner(
	embedded func(directory string) error,
	cache func() (string, error),
	attempt func(install func(directory string) error, fallbackPaths bool) (rewritten bool, err error),
) error {
	if embedded != nil {
		if _, err := attempt(embedded, true); err == nil || errors.Is(err, errAttemptAlive) {
			return err
		}
	}
	cached, err := cache()
	if err != nil {
		return err
	}
	install := func(directory string) error { return os.CopyFS(directory, os.DirFS(cached)) }
	rewritten, err := attempt(install, true)
	if err != nil && rewritten && !errors.Is(err, errAttemptAlive) {
		_, err = attempt(install, false)
	}
	if err != nil && !errors.Is(err, errAttemptAlive) {
		// A cached build that cannot start is rebuilt next time.
		err = errors.Join(err, os.RemoveAll(cached))
	}
	return err
}

var errAttemptAlive = errors.New("the failed iOS runner could not be stopped and may still act on the device")

// attempt starts test-without-building on the products that install writes. When it returns an
// error other than errAttemptAlive, the runner has exited and is uninstalled.
func (b *iosBackend) attempt(install func(directory string) error, fallbackPaths bool, readyTimeout time.Duration) (rewritten bool, err error) {
	dir, err := os.MkdirTemp(b.reservation, "session-")
	if err != nil {
		return false, err
	}
	b.dir = dir
	b.stopped, b.stopHeartbeat = make(chan struct{}), make(chan struct{})
	started := false
	defer func() {
		// close waits for stopped, also when there was nothing to stop.
		if !started {
			close(b.stopped)
		}
	}()
	products := filepath.Join(dir, "products")
	if err := os.Mkdir(products, 0700); err != nil {
		return rewritten, err
	}
	if err := install(products); err != nil {
		return rewritten, err
	}
	runs, err := filepath.Glob(filepath.Join(products, "*.xctestrun"))
	if err != nil || len(runs) != 1 {
		return rewritten, errors.New("iOS runner products have no single xctestrun file")
	}
	rewritten, unexpected, err := prepareXctestrun(runs[0], fallbackPaths)
	if err != nil {
		return false, err
	}
	heartbeat := filepath.Join(dir, "heartbeat")
	if err := os.WriteFile(heartbeat, nil, 0600); err != nil {
		return rewritten, err
	}
	listener, err := b.listen()
	if err != nil {
		return rewritten, err
	}
	// Closing the listener removes the socket. The runner connects once.
	defer listener.Close()
	log, err := os.Create(filepath.Join(dir, "xcodebuild.log"))
	if err != nil {
		return rewritten, err
	}
	if len(unexpected) > 0 {
		fmt.Fprintf(log, "device: this Xcode writes other test settings (%s), so XCTest may record the simulator's screen\n", strings.Join(unexpected, ", "))
	}
	command := exec.Command("xcodebuild", "test-without-building",
		"-xctestrun", runs[0],
		"-destination", "platform=iOS Simulator,id="+b.device,
		"-derivedDataPath", filepath.Join(dir, "derived"),
		"-parallel-testing-enabled", "NO", "-test-timeouts-enabled", "NO")
	command.Env = iosEnvironment("TEST_RUNNER_NIDUS_DEVICE_IPC="+dir, "TEST_RUNNER_NIDUS_DEVICE_SOCKET="+b.socketPath())
	command.Stdout, command.Stderr = log, log
	command.ExtraFiles = []*os.File{b.lock}
	// Terminal signals go to the owning process, which stops the runner in order.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = command.Start()
	log.Close()
	if err != nil {
		return rewritten, fmt.Errorf("start iOS XCTest runner: %w", err)
	}
	started = true
	stopped, stopHeartbeat := b.stopped, b.stopHeartbeat
	b.kill = func() { command.Process.Kill() }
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
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	readyErr := b.accept(ctx, listener)
	if readyErr == nil {
		return rewritten, nil
	}
	if errors.Is(readyErr, context.DeadlineExceeded) {
		readyErr = fmt.Errorf("iOS XCTest runner was not ready after %s", readyTimeout)
	}
	if detail := logTail(filepath.Join(dir, "xcodebuild.log")); detail != "" {
		readyErr = fmt.Errorf("%w\n%s", readyErr, detail)
	}
	b.endHeartbeat()
	os.WriteFile(filepath.Join(dir, "stop"), nil, 0600)
	if b.restarting {
		return rewritten, errors.Join(readyErr, errAttemptAlive)
	}
	select {
	case <-stopped:
	case <-time.After(iosStopTimeout):
		command.Process.Kill()
		select {
		case <-stopped:
		case <-time.After(iosStopTimeout):
			return rewritten, errors.Join(readyErr, errAttemptAlive)
		}
	}
	// Killing xcodebuild leaves the app on the simulator running. Uninstalling ends it.
	if err := b.uninstallRunner(); err != nil {
		return rewritten, errors.Join(readyErr, err, errAttemptAlive)
	}
	return rewritten, errors.Join(readyErr, os.RemoveAll(dir))
}

// socketPath is short, because a Unix socket path holds about 100 bytes.
func (b *iosBackend) socketPath() string {
	name := filepath.Base(b.lock.Name())
	return filepath.Join(filepath.Dir(b.lock.Name()), name[:min(len(name), 12)]+".ios-sock")
}

func (b *iosBackend) listen() (net.Listener, error) {
	path := b.socketPath()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen for the iOS XCTest runner: %w", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, errors.Join(err, listener.Close())
	}
	return listener, nil
}

// accept waits for the runner to connect, which is how it says that it is ready.
func (b *iosBackend) accept(ctx context.Context, listener net.Listener) error {
	type accepted struct {
		conn net.Conn
		err  error
	}
	result := make(chan accepted, 1)
	go func() {
		conn, err := listener.Accept()
		result <- accepted{conn, err}
	}()
	var err error
	select {
	case got := <-result:
		if got.err == nil {
			b.serve(got.conn)
		}
		return got.err
	case <-ctx.Done():
		err = ctx.Err()
	case <-b.stopped:
		err = b.stoppedError()
	}
	listener.Close()
	if got := <-result; got.conn != nil {
		got.conn.Close()
	}
	return err
}

func (b *iosBackend) serve(conn net.Conn) {
	replies, disconnected, stopped := make(chan iosReply), make(chan struct{}), b.stopped
	b.conn, b.replies = conn, replies
	b.disconnectedMu.Lock()
	b.disconnected = disconnected
	b.disconnectedMu.Unlock()
	go func() {
		// Whoever sees replies closed also sees disconnected closed.
		defer close(replies)
		defer close(disconnected)
		defer conn.Close()
		decoder := json.NewDecoder(bufio.NewReader(conn))
		for {
			var reply iosReply
			if err := decoder.Decode(&reply); err != nil {
				return
			}
			select {
			case replies <- reply:
			case <-stopped:
				return
			}
		}
	}()
}

func (b *iosBackend) stoppedError() error {
	if b.exitErr == nil {
		return errors.New("iOS XCTest runner ended without a response")
	}
	return fmt.Errorf("iOS XCTest runner stopped: %w (log: %s)", b.exitErr, filepath.Join(b.dir, "xcodebuild.log"))
}

// errRunnerGone is what receive returns once the runner can't answer any more.
var errRunnerGone = errors.New("the runner on the simulator stopped")

// gone reports whether the runner's connection or xcodebuild has ended.
func (b *iosBackend) gone() bool {
	select {
	case <-b.disconnected:
		return true
	case <-b.stopped:
		return true
	default:
		return false
	}
}

// goneError says that the runner stopped and what to do, which is one of the protocol's errors. It
// doesn't wait for xcodebuild, so the reason is there only if it is already in the log.
func (b *iosBackend) goneError(remedy error) error {
	path := filepath.Join(b.dir, "xcodebuild.log")
	reason := ""
	if found := failureReason(path); found != "" {
		reason = " (" + found + ")"
	}
	return fmt.Errorf("%w%s; %w.\nIts log, until done: %s", errRunnerGone, reason, remedy, path)
}

// failureReasons are the ways an XCTest runner ends that are worth telling. Only these words are
// ever shown, because the rest of a log line can hold text given to type.
var failureReasons = []string{
	"Failed to get matching snapshot",
	"Failed to synthesize event",
	"Failed to activate application",
	"Failed to launch application",
	"Failed to terminate application",
	"Restarting after unexpected exit, crash, or test timeout",
}

// failureReason returns the last known reason near the end of xcodebuild's log, or "".
func failureReason(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	if info, err := file.Stat(); err == nil && info.Size() > iosLogTailBytes {
		if _, err := file.Seek(-iosLogTailBytes, io.SeekEnd); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, iosLogTailBytes))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range slices.Backward(lines) {
		// XCTest writes a failure as "<file>:<line>: error: -[<test>] : <reason>".
		if _, failure, found := strings.Cut(line, ": error: -["); found {
			_, line, _ = strings.Cut(failure, "] : ")
		}
		for _, reason := range failureReasons {
			if strings.HasPrefix(line, reason) {
				return reason
			}
		}
	}
	return ""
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
		case "CC", "CXX", "CPPFLAGS", "LDFLAGS", "LIBRARY_PATH", "TEST_RUNNER_NIDUS_DEVICE_IPC", "TEST_RUNNER_NIDUS_DEVICE_SOCKET":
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
	if request.Frames || request.Trace != "" {
		return protocol.Result{}, protocol.ErrUnsupported
	}
	if request.Op == "screenshot" {
		output, err := b.simctl(ctx, "io", b.device, "screenshot", request.Path).CombinedOutput()
		if err != nil {
			return protocol.Result{}, fmt.Errorf("iOS screenshot: %w: %s", err, strings.TrimSpace(string(output)))
		}
		return protocol.Result{Path: request.Path}, nil
	}
	switch request.Op {
	case "record-start":
		return protocol.Result{}, b.startRecording(ctx, request.Path)
	case "record-stop":
		return b.stopRecording()
	case "perf":
		return b.perf(ctx)
	case "set":
		return protocol.Result{}, b.set(ctx, request.Setting, request.Value)
	case "install":
		return b.install(ctx, request.Path)
	case "react":
		name, err := b.simctl(ctx, "getenv", b.device, "SIMULATOR_DEVICE_NAME").Output()
		if err != nil {
			return protocol.Result{}, fmt.Errorf("read the simulator's name: %w", err)
		}
		return react.Read(ctx, request.Port, b.app, strings.TrimSpace(string(name)), request.Filter)
	}
	if request.Op == "logs" {
		return b.logs(ctx, request.Last)
	}
	if b.failed != nil {
		return protocol.Result{}, b.failed
	}
	if b.gone() {
		return protocol.Result{}, b.goneError(protocol.ErrBackendStopped)
	}
	if b.home && (request.Op == "tap" || request.Op == "taps" || request.Op == "hold" || request.Op == "fill") && !showsSystemDialog(b.screen) {
		return protocol.Result{}, fmt.Errorf("%w: this is the home screen. Use open <bundle id> to open an app.", protocol.ErrNotSent)
	}
	if request.Op == "stop" {
		return b.stop(ctx, request.App)
	}
	if b.appStopped && request.Op != "open" && request.Op != "relaunch" && request.Op != "home" {
		return protocol.Result{}, fmt.Errorf("%w: %s was stopped. Use open to start an app.", protocol.ErrNotSent, b.app)
	}
	// launching is set when the app is started by this call before the runner sees it, and begun once this
	// call has done something to an app.
	launching, begun := false, false
	if scheme, isURL := protocol.Scheme(request.App); request.Op == "relaunch" && isURL {
		launching = true
		bundle, err := b.stopForLink(ctx, scheme)
		if err != nil {
			return protocol.Result{}, err
		}
		if err := b.openLink(ctx, request.App); err != nil {
			return protocol.Result{}, err
		}
		begun = true
		request.Op, request.App = "open", bundle
	} else if request.Op == "relaunch" {
		launching = true
		bundle, _, err := b.terminate(ctx, request.Op, request.App)
		if err != nil {
			return protocol.Result{}, err
		}
		begun = true
		// The runner starts it again.
		request.Op, request.App = "open", bundle
	} else if request.Op == "open" && isURL {
		bundle, err := b.appForScheme(ctx, scheme)
		if err != nil {
			return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
		}
		launching = !b.running(ctx, bundle)
		if err := b.openLink(ctx, request.App); err != nil {
			return protocol.Result{}, err
		}
		begun = true
		// The runner reads the app that took the link.
		request.App = bundle
	} else if request.Op == "open" {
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
	if err := ctx.Err(); err != nil {
		return protocol.Result{}, err
	}
	if _, err := b.lateAnswer(ctx); errors.Is(err, errRunnerGone) {
		return protocol.Result{}, b.goneError(protocol.ErrBackendStopped)
	} else if err != nil {
		if request.Op == "snapshot" || begun {
			return protocol.Result{}, errNoAnswer
		}
		return protocol.Result{}, fmt.Errorf("%w: the app has not answered an earlier step yet", protocol.ErrNotSent)
	}
	if request.Op == "hide-keyboard" {
		if err := os.WriteFile(b.keyboardMark(), nil, 0600); err != nil {
			return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
		}
	}
	started := time.Now()
	b.sequence++
	payload, err := json.Marshal(struct {
		ID int `json:"id"`
		protocol.Command
		Touches []touch `json:"touches,omitempty"`
	}{b.sequence, forRunner(request), touches(request.Taps, request.Gap)})
	if err != nil {
		return protocol.Result{}, err
	}
	var reply iosReply
	if _, err = b.conn.Write(append(payload, '\n')); err != nil {
		err = errRunnerGone
	} else {
		reply, err = b.receive(ctx, b.sequence)
	}
	if errors.Is(err, errRunnerGone) {
		if request.Op == "snapshot" {
			return protocol.Result{}, b.goneError(protocol.ErrBackendStopped)
		}
		return protocol.Result{}, b.goneError(protocol.ErrStoppedDuringAction)
	}
	if err != nil {
		b.owed = &sentRequest{id: b.sequence, command: request}
		return protocol.Result{}, errNoAnswer
	}
	if reply.Error != "" {
		if reply.NotSent {
			return protocol.Result{}, fmt.Errorf("%w: %s", protocol.ErrNotSent, reply.Error)
		}
		return protocol.Result{}, errors.New(reply.Error)
	}
	b.moved(request)
	switch request.Op {
	case "open":
		if reply.Cold || launching {
			reply.Launch = protocol.LaunchQuiet
		}
	case "swipe":
		// What a pull starts, such as a refresh, can take a moment to show.
		reply.Inert = request.Direction != "down"
	case "snapshot":
		reply.Result.Height = reply.Height
		reply.Elements = mergeSwitches(customValues(reply.Elements))
		b.screen, b.stuckApp = reply.Elements, false
	case "tap":
		reply.Inert = !mightReact(b.screen, request.X, request.Y)
	case "taps":
		reply.Inert = !slices.ContainsFunc(request.Taps, func(tap protocol.TapPoint) bool { return mightReact(b.screen, tap.X, tap.Y) })
		reply.TapsSent = protocol.TapsSent{Unwatched: true}
		if !request.Untimed {
			reply.TapsSent.Downs = b.touchTimes(started, len(request.Taps))
		}
	case "scroll":
		reply.Inert = true
	}
	return reply.Result, nil
}

// forRunner is the command as the XCTest runner takes it. Its scroll picks its own points, so a scroll
// that has points goes as a swipe, whose direction is the finger's.
func forRunner(command protocol.Command) protocol.Command {
	if command.Op != "scroll" || command.X2 == 0 {
		return command
	}
	command.Op = "swipe"
	if command.Direction == "down" {
		command.Direction = "up"
	} else {
		command.Direction = "down"
	}
	return command
}

func showsSystemDialog(screen []protocol.Element) bool {
	for _, element := range screen {
		if element.Role == "system-dialog" {
			return true
		}
	}
	return false
}

func (b *iosBackend) openLink(ctx context.Context, link string) error {
	if output, err := b.simctl(ctx, "openurl", b.device, link).CombinedOutput(); err != nil {
		return fmt.Errorf("open the link: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// stopForLink stops the opened app so that a link can start it, and returns its bundle id. It refuses
// before that if the link would go to another app.
func (b *iosBackend) stopForLink(ctx context.Context, scheme string) (string, error) {
	if b.app == "" {
		return "", fmt.Errorf("%w: %s", protocol.ErrNotSent, protocol.NoAppForLink)
	}
	owner, err := b.appForScheme(ctx, scheme)
	if err != nil {
		return "", fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	if owner != b.app {
		return "", fmt.Errorf("%w: %s: links open %s, not %s, the app opened in this session. Use open for the link.", protocol.ErrNotSent, scheme, owner, b.app)
	}
	if _, _, err := b.terminate(ctx, "relaunch", b.app); err != nil {
		return "", err
	}
	// If the link fails now, nothing may read the app, which would start it.
	b.appStopped, b.screen = true, nil
	return b.app, nil
}

func (b *iosBackend) running(ctx context.Context, bundle string) bool {
	listed, err := b.simctl(ctx, "spawn", b.device, "launchctl", "list").Output()
	return err != nil || isRunning(listed, bundle)
}

func isRunning(listed []byte, bundle string) bool {
	for _, line := range strings.Split(string(listed), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] != "-" && strings.HasPrefix(fields[2], "UIKitApplication:"+bundle+"[") {
			return true
		}
	}
	return false
}

// stop closes an app and keeps its data. The opened app stays the one that relaunch and logs use.
func (b *iosBackend) stop(ctx context.Context, app string) (protocol.Result, error) {
	bundle, running, err := b.terminate(ctx, "stop", app)
	if err != nil {
		return protocol.Result{}, err
	}
	if bundle == b.app && !b.home {
		b.appStopped, b.screen = true, nil
	}
	if !running {
		return protocol.Result{Text: bundle + " was not running"}, nil
	}
	return protocol.Result{Text: "Stopped " + bundle}, nil
}

// terminate ends the app that relaunch or stop is about: the one named, or the opened one. It
// reports whether the app was running.
func (b *iosBackend) terminate(ctx context.Context, op, bundle string) (_ string, running bool, err error) {
	if bundle == "" {
		bundle = b.app
	}
	if bundle == "" {
		return "", false, fmt.Errorf("%w: open an app first, or name one: %s <bundle id>", protocol.ErrNotSent, op)
	}
	if strings.HasPrefix(bundle, "-") || b.simctl(ctx, "get_app_container", b.device, bundle, "app").Run() != nil {
		return "", false, fmt.Errorf("%w: app %q is not installed on simulator %s", protocol.ErrNotSent, bundle, b.device)
	}
	output, err := b.simctl(ctx, "terminate", b.device, bundle).CombinedOutput()
	if err != nil {
		if bytes.Contains(output, []byte("found nothing to terminate")) {
			return bundle, false, nil
		}
		return "", false, fmt.Errorf("stop the app: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return bundle, true, nil
}

// logs reads what the opened app logged, without the lines Apple's frameworks log in its process.
func (b *iosBackend) logs(ctx context.Context, last time.Duration) (protocol.Result, error) {
	if b.app == "" {
		return protocol.Result{}, errors.New("open an app first")
	}
	container, err := b.simctl(ctx, "get_app_container", b.device, b.app, "app").Output()
	if err != nil {
		return protocol.Result{}, fmt.Errorf("find app %q: %w", b.app, err)
	}
	plist := filepath.Join(strings.TrimSpace(string(container)), "Info.plist")
	name, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", plist).Output()
	if err != nil {
		return protocol.Result{}, fmt.Errorf("read the app's executable name: %w", err)
	}
	output, err := b.simctl(ctx, "spawn", b.device, "log", "show",
		"--last", fmt.Sprintf("%ds", int(last.Seconds())), "--style", "compact",
		"--predicate", logPredicate(strings.TrimSpace(string(name)))).Output()
	if err != nil {
		return protocol.Result{}, fmt.Errorf("read the simulator's log: %w", err)
	}
	text := string(output)
	if strings.HasPrefix(text, "Timestamp") {
		_, text, _ = strings.Cut(text, "\n")
	}
	return protocol.Result{Text: text}, nil
}

func logPredicate(process string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(process)
	return `process == "` + escaped + `" AND eventType == logEvent AND NOT (subsystem BEGINSWITH "com.apple.")`
}

// appForScheme finds the installed app that opens links with the scheme.
func (b *iosBackend) appForScheme(ctx context.Context, scheme string) (string, error) {
	if scheme == "http" || scheme == "https" {
		return "com.apple.mobilesafari", nil
	}
	listed, err := b.simctl(ctx, "listapps", b.device).Output()
	if err != nil {
		return "", fmt.Errorf("list installed apps: %w", err)
	}
	convert := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", "-")
	convert.Stdin = bytes.NewReader(listed)
	converted, err := convert.Output()
	if err != nil {
		return "", fmt.Errorf("read the list of installed apps: %w", err)
	}
	var apps map[string]struct{ Path string }
	if err := json.Unmarshal(converted, &apps); err != nil {
		return "", fmt.Errorf("read the list of installed apps: %w", err)
	}
	var found []string
	for bundle, app := range apps {
		types, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleURLTypes", "json", "-o", "-", filepath.Join(app.Path, "Info.plist")).Output()
		if err != nil {
			// An app that handles no links has no such key.
			continue
		}
		if declaresScheme(types, scheme) {
			found = append(found, bundle)
		}
	}
	slices.Sort(found)
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no app on the simulator opens %s: links", scheme)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("more than one app opens %s: links: %s", scheme, strings.Join(found, ", "))
}

func declaresScheme(urlTypes []byte, scheme string) bool {
	var types []struct{ CFBundleURLSchemes []string }
	if json.Unmarshal(urlTypes, &types) != nil {
		return false
	}
	for _, entry := range types {
		if slices.ContainsFunc(entry.CFBundleURLSchemes, func(declared string) bool { return strings.EqualFold(declared, scheme) }) {
			return true
		}
	}
	return false
}

// receive waits for the answer to a request. It fails at once with errRunnerGone when the connection
// closes: xcodebuild can take much longer to exit than a caller waits.
func (b *iosBackend) receive(ctx context.Context, id int) (iosReply, error) {
	for {
		select {
		case reply, open := <-b.replies:
			if !open {
				return iosReply{}, errRunnerGone
			}
			// A read may have timed out before its answer arrived.
			if reply.ID == id {
				return reply, nil
			}
		case <-b.stopped:
			return iosReply{}, errRunnerGone
		case <-ctx.Done():
			if b.gone() {
				return iosReply{}, errRunnerGone
			}
			return iosReply{}, ctx.Err()
		}
	}
}

var (
	// masked is a value that hides what it stands for, whole or in part.
	masked = regexp.MustCompile(`[•●∙]|\*\s*\*|^[\s·*]+$`)
	// wordStart is where a word starts inside a name such as pinInput or CVVField.
	wordStart = regexp.MustCompile(`([a-z0-9])([A-Z])|([A-Z])([A-Z][a-z])`)
	// secretWords are in the name of a password or code field, once it is split into lower case words.
	secretWords = regexp.MustCompile(`pass ?(word|code|phrase|key)|secret|verification|one ?time|([0-9]+|four|five|six|eight) ?digit` +
		`|\b(security|access|login|sms|auth|authentication|confirmation) ?code|\bm?pin ?codes?\b|\b(m?pin|cvv|cvc|otp)s?[0-9]*\b`)
)

// namesSecret reports whether a label or id could be that of a field for a password, PIN or code.
func namesSecret(name string) bool {
	plain := strings.NewReplacer("_", " ", "-", " ")
	split := wordStart.ReplaceAllString(name, "$1$3 $2$4")
	return secretWords.MatchString(strings.ToLower(plain.Replace(split))) || secretWords.MatchString(strings.ToLower(plain.Replace(name)))
}

// customValues keeps the value of an element of the app's own (role other) only where it says something
// new: not a scroll bar's or a keyboard's, not one that repeats the label, and none that is or may be
// a password field's. Such an element can stand in for a text field that the app hides from
// accessibility, so XCTest doesn't say that it is one.
func customValues(elements []protocol.Element) []protocol.Element {
	for index, element := range elements {
		if element.Role != "other" || element.Value == "" {
			continue
		}
		same := strings.Join(strings.Fields(element.Value), " ") == strings.Join(strings.Fields(element.Label), " ")
		private := masked.MatchString(element.Value) || namesSecret(element.Label) || namesSecret(element.ID) ||
			slices.ContainsFunc(elements, func(field protocol.Element) bool { return field.Private() && overlaps(field, element) })
		if same || private || strings.Contains(element.Label, "scroll bar") || protocol.OnKeyboard(element, elements, "point") {
			elements[index].Value = ""
		}
	}
	return elements
}

func overlaps(one, other protocol.Element) bool {
	return one.X < other.X+other.Width && other.X < one.X+one.Width && one.Y < other.Y+other.Height && other.Y < one.Y+one.Height
}

// mergeSwitches makes one element of a switch that XCTest lists twice, as the row and as the
// control inside it. The row keeps its label, id and state and takes the control's frame, which is
// where a touch toggles it. A switch with anything else to touch inside it is left as it is.
func mergeSwitches(elements []protocol.Element) []protocol.Element {
	merged := make([]protocol.Element, 0, len(elements))
next:
	for index := 0; index < len(elements); index++ {
		row := elements[index]
		merged = append(merged, row)
		if row.Role != "switch" || row.Order == 0 || (row.Label == "" && row.ID == "") {
			continue
		}
		control, outer := -1, row
		for inside := index + 1; inside < len(elements) && elements[inside].Order <= row.End; inside++ {
			element := elements[inside]
			if element.Order <= row.Order || !element.Blocks || isTitleOf(element, row) {
				continue
			}
			same := element.Role == "switch" && element.Value == row.Value &&
				element.Order > outer.Order && element.Order <= outer.End
			if !same {
				continue next
			}
			control, outer = inside, element
		}
		if control < 0 {
			continue
		}
		place := &merged[len(merged)-1]
		place.X, place.Y, place.Width, place.Height = outer.X, outer.Y, outer.Width, outer.Height
		place.Seen = outer.Seen
		for inside := index + 1; inside < len(elements) && elements[inside].Order <= row.End; inside++ {
			if !elements[inside].Blocks {
				merged = append(merged, elements[inside])
			}
		}
		for index+1 < len(elements) && elements[index+1].Order <= row.End {
			index++
		}
	}
	return merged
}

// isTitleOf reports whether element is the button XCTest makes of a switch row's own label.
func isTitleOf(element, row protocol.Element) bool {
	if element.Role != "button" || element.ID != row.ID || element.Label == "" {
		return false
	}
	return element.Label == row.Label || row.ID != "" && strings.HasPrefix(row.Label, element.Label)
}

// staticRoles are the roles of elements that usually do nothing when tapped.
var staticRoles = []string{"text", "image", "window", "navigation-bar", "toolbar", "collection-view", "scroll-view", "table"}

// mightReact reports whether anything at the point could respond to a tap. An empty screen
// says nothing about the point, so it counts as something that could.
func mightReact(screen []protocol.Element, x, y int) bool {
	for _, element := range screen {
		inside := x >= element.X && x < element.X+element.Width && y >= element.Y && y < element.Y+element.Height
		if inside && !slices.Contains(staticRoles, element.Role) {
			return true
		}
	}
	return len(screen) == 0
}

// Park readies the running XCTest runner for another session.
func (b *iosBackend) Park(ctx context.Context) error {
	if b.recording != nil {
		if _, err := b.stopRecording(); err != nil {
			return err
		}
	}
	if err := b.restoreSettings(ctx); err != nil {
		return err
	}
	if b.failed != nil {
		return b.failed
	}
	if b.gone() {
		return errRunnerGone
	}
	lateCtx, cancel := context.WithTimeout(ctx, parkLateWait)
	_, err := b.lateAnswer(lateCtx)
	cancel()
	if err != nil {
		return err
	}
	b.app, b.screen, b.home, b.appStopped = "", nil, false, false
	b.sequence++
	if _, err := fmt.Fprintf(b.conn, "{\"id\":%d,\"op\":\"reset\"}\n", b.sequence); err != nil {
		return fmt.Errorf("send to the iOS XCTest runner: %w", err)
	}
	reply, err := b.receive(ctx, b.sequence)
	if err != nil {
		b.owed = &sentRequest{id: b.sequence, command: protocol.Command{Op: "reset"}}
		return err
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	b.stuckApp = false
	b.keyboardShown()
	return nil
}

// Stopped is closed once the XCTest runner is gone. xcodebuild can outlive it: when the simulator
// is shut down it boots it again and waits.
func (b *iosBackend) Stopped() <-chan struct{} {
	b.disconnectedMu.Lock()
	defer b.disconnectedMu.Unlock()
	return b.disconnected
}

func (b *iosBackend) Close() error {
	var recordErr error
	if b.recording != nil {
		_, recordErr = b.stopRecording()
	}
	return errors.Join(recordErr, b.restoreSettings(context.Background()), b.close())
}

func (b *iosBackend) close() error {
	if b.owed != nil || b.failed != nil {
		// A runner that doesn't answer doesn't look at the stop file either.
		if err := b.endRunner(); err != nil {
			return err
		}
		return os.RemoveAll(b.reservation)
	}
	b.endHeartbeat()
	stopErr := os.WriteFile(filepath.Join(b.dir, "stop"), nil, 0600)
	select {
	case <-b.disconnected:
		// With no runner left to stop, xcodebuild has nothing to finish.
		b.kill()
	default:
	}
	timer := time.NewTimer(iosStopTimeout)
	defer timer.Stop()
	select {
	case <-b.stopped:
		if b.exitErr == nil {
			// A runner that ends in order brings the keyboard back.
			b.keyboardShown()
		}
		return errors.Join(stopErr, b.removeRunner())
	case <-timer.C:
	}
	// After a session that relaunched apps, xcodebuild looks for their crash reports for a while
	// before it exits. Once the runner itself is gone there is nothing to wait for.
	select {
	case <-b.disconnected:
		b.kill()
		select {
		case <-b.stopped:
			return errors.Join(stopErr, b.removeRunner())
		case <-time.After(iosStopTimeout):
		}
	default:
	}
	return errors.Join(stopErr, errors.New("iOS XCTest process did not exit and still owns the device"))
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
