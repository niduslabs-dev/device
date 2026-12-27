package ios

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	// parkLateWait is how long done waits for a late answer before it ends the runner.
	parkLateWait = 2 * time.Second
	// typedPerSecond is how fast the runner types, and actionLength how long any other action can go on.
	typedPerSecond = 60
	actionLength   = time.Second
	// longestLanding is the longest action a restart waits out. A longer one has to end by itself.
	longestLanding = 20 * time.Second
	// askTimeout is for a request of the backend's own, of which a restart makes up to two.
	askTimeout = 4 * time.Second
	// leastReady is the least time a restart leaves the new runner to start in. It is usually ready in 3 s.
	leastReady  = 15 * time.Second
	springboard = "com.apple.springboard"
)

// lateWait is how long Recover waits for a late answer. The rest of protocol.RecoverLimit is for a restart.
var lateWait = 15 * time.Second

var errNoAnswer = errors.New("the app or the iOS runner gave no answer in time")

// sentRequest is a request the runner got.
type sentRequest struct {
	id      int
	command protocol.Command
}

func (s *sentRequest) isRead() bool { return s.command.Op == "snapshot" }

// length is how long the simulator can go on with the action after its runner has ended, because
// touches and keys are handed over all at once.
func (s *sentRequest) length() time.Duration {
	if s.isRead() {
		return 0
	}
	typed := time.Duration(len([]rune(s.command.Text))) * time.Second / typedPerSecond
	return actionLength + protocol.TapsLength(s.command.Taps, s.command.Gap) + typed
}

// name is the action as the caller knows it.
func (s *sentRequest) name() string {
	if s.command.Op == "fill" {
		return "type"
	}
	return s.command.Op
}

// lateAnswer waits for the owed answer, if there is one, and drops it. The note says how the late
// action ended.
func (b *iosBackend) lateAnswer(ctx context.Context) (note string, err error) {
	if b.owed == nil {
		return "", nil
	}
	reply, err := b.receive(ctx, b.owed.id)
	if err != nil {
		return "", err
	}
	owed := b.owed
	b.owed = nil
	switch {
	case owed.isRead():
		return "", nil
	case reply.Error != "" && reply.NotSent:
		return fmt.Sprintf("The earlier %s answered late: nothing was sent, because %s", owed.name(), reply.Error), nil
	case reply.Error != "":
		return fmt.Sprintf("The earlier %s answered late, with an error: %s", owed.name(), reply.Error), nil
	}
	b.moved(owed.command)
	return fmt.Sprintf("The earlier %s answered late: it was sent.", owed.name()), nil
}

// moved notes which app the runner reads after an action.
func (b *iosBackend) moved(command protocol.Command) {
	switch command.Op {
	case "open":
		b.app, b.home, b.appStopped = command.App, false, false
	case "home":
		b.home, b.appStopped = true, false
	}
}

// Recover makes the runner ready for op after a request that it didn't answer in time. It waits for
// the late answer, and starts another runner if none comes. The app is left as it is.
func (b *iosBackend) Recover(ctx context.Context, op string) (note string, err error) {
	if b.owed == nil || b.failed != nil {
		return "", b.failed
	}
	deadline := time.Now().Add(protocol.RecoverLimit)
	if limit, limited := ctx.Deadline(); limited {
		deadline = limit
	}
	owed := b.owed
	if owed.isRead() && (op == "stop" || op == "relaunch") {
		// Ending the app is what frees a read that waits for it.
		return "", nil
	}
	lateCtx, cancel := context.WithTimeout(ctx, lateWait)
	note, err = b.lateAnswer(lateCtx)
	cancel()
	switch {
	case err == nil:
		return note, nil
	case ctx.Err() != nil:
		return "", errNoAnswer
	case errors.Is(err, errRunnerGone):
	case owed.isRead() && b.stuckApp:
		return "", errors.New("the app still gives no answer, also with a new iOS runner. Its main thread is probably blocked. Run see to try again, or relaunch to start the app again")
	case owed.length() > longestLanding:
		return "", fmt.Errorf("the earlier %s may still be going on. Run see again in a moment", owed.name())
	}
	if err := b.restart(deadline); err != nil {
		b.failed = fmt.Errorf("the iOS runner stopped answering and could not be started again (%w); %w", err, protocol.ErrBackendStopped)
		return "", b.failed
	}
	b.stuckApp = owed.isRead()
	note = "The iOS runner stopped answering, so it was started again. The app was left as it is."
	if !owed.isRead() {
		note += fmt.Sprintf(" Whether the earlier %s was sent is not known.", owed.name())
	}
	return note, nil
}

// restart ends the runner and starts another one in the same session, on the same app, by the deadline.
// It goes on when the caller goes away, because half a restart would lose the session.
func (b *iosBackend) restart(deadline time.Time) error {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	owed := b.owed
	if err := b.endRunner(); err != nil {
		return err
	}
	b.owed, b.screen = nil, nil
	b.restarting = true
	if err := b.launch(time.Until(deadline) - 2*askTimeout); err != nil {
		return err
	}
	b.restarting = false
	b.showKeyboard()
	if owed.command.Op == "open" {
		b.moved(owed.command)
	}
	if b.app != "" && !b.home {
		front, err := b.attach(ctx, b.app)
		if err != nil {
			return err
		}
		b.home = owed.command.Op == "home" && !front
	} else if owed.command.Op == "home" {
		b.home = true
	}
	if b.home {
		b.appStopped = false
		_, err := b.attach(ctx, springboard)
		return err
	}
	return nil
}

// attach makes the runner read an app without starting it or bringing it to the front.
func (b *iosBackend) attach(ctx context.Context, app string) (front bool, err error) {
	reply, err := b.ask(ctx, "attach", app)
	return reply.Foreground, err
}

// ask sends the runner a request of the backend's own, which does nothing to the app.
func (b *iosBackend) ask(ctx context.Context, op, app string) (iosReply, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	b.sequence++
	if _, err := fmt.Fprintf(b.conn, "{\"id\":%d,\"op\":%q,\"app\":%q}\n", b.sequence, op, app); err != nil {
		return iosReply{}, errRunnerGone
	}
	reply, err := b.receive(ctx, b.sequence)
	if err != nil {
		if !errors.Is(err, errRunnerGone) {
			b.owed = &sentRequest{id: b.sequence, command: protocol.Command{Op: op, App: app}}
			err = errNoAnswer
		}
		return iosReply{}, err
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

// endRunner ends the runner at once and returns when it is gone from the simulator and nothing it sent
// can still land. It can be called again after an error.
func (b *iosBackend) endRunner() error {
	b.endHeartbeat()
	b.conn.Close()
	b.kill()
	ended := time.Now()
	select {
	case <-b.stopped:
	case <-time.After(iosStopTimeout):
		return errors.New("iOS XCTest process did not exit and still owns the device")
	}
	// Killing xcodebuild leaves the app on the simulator running. Uninstalling ends it.
	if err := b.uninstallRunner(); err != nil {
		return err
	}
	if b.owed != nil {
		time.Sleep(time.Until(ended.Add(b.owed.length())))
	}
	return os.RemoveAll(b.dir)
}

func (b *iosBackend) endHeartbeat() {
	if b.stopHeartbeat != nil {
		close(b.stopHeartbeat)
		b.stopHeartbeat = nil
	}
}

// The software keyboard is hidden by a flag of the whole simulator, which only a runner can clear. A
// file beside the lock says that it may be set, for the runner after one that was ended.
func (b *iosBackend) keyboardMark() string { return filepath.Clean(b.lock.Name()) + ".keyboard" }

func (b *iosBackend) keyboardShown() { os.Remove(b.keyboardMark()) }

// showKeyboard clears the flag if an earlier runner may have left it set.
func (b *iosBackend) showKeyboard() {
	if _, err := os.Stat(b.keyboardMark()); err != nil {
		return
	}
	if _, err := b.ask(context.Background(), "show-keyboard", ""); err == nil {
		b.keyboardShown()
	}
}
