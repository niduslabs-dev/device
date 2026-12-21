package android

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	minPhoneSDK       = 33
	connectionTimeout = 3 * time.Second
)

// phoneRecordScript is recordScript for a phone, run behind the same recordWrapper. It survives the hangup of a pulled cable long
// enough to stop the recorder, and falls back to screenrecord's own time limit where a
// manufacturer's build refuses an unlimited one.
const phoneRecordScript = `trap '' HUP
screenrecord --time-limit 0 $f &
pid=$!
sleep 0.5
if ! kill -0 $pid 2>/dev/null; then
  screenrecord $f &
  pid=$!
  sleep 0.5
  kill -0 $pid 2>/dev/null || exit 1
fi
echo recording
read -r _
kill -INT $pid 2>/dev/null
wait $pid`

// phoneRecordClearScript stops a recorder an earlier session left running, before its video is deleted.
// Recorders writing anywhere else are not touched.
const phoneRecordClearScript = `for p in $(pidof screenrecord); do
  grep -q nidus-device-record /proc/$p/cmdline 2>/dev/null && kill -INT $p
done`

func (a *androidBackend) checkVersion(ctx context.Context) error {
	output, err := a.run(ctx, "shell", "getprop", "ro.build.version.sdk")
	if err != nil {
		return a.explainDisconnect(fmt.Errorf("read the phone's Android version: %w", err))
	}
	sdk, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err == nil && sdk < minPhoneSDK {
		return fmt.Errorf("%s runs Android API %d. device needs Android 13 (API %d) or newer", a.serial, sdk, minPhoneSDK)
	}
	return nil
}

// disconnected reports that adb no longer has the phone in a usable state.
func (a *androidBackend) disconnected() bool {
	ctx, cancel := context.WithTimeout(context.Background(), connectionTimeout)
	defer cancel()
	output, err := a.run(ctx, "get-state")
	if ctx.Err() != nil {
		return false
	}
	return err != nil || strings.TrimSpace(string(output)) != "device"
}

// disconnectedError says the phone is gone, in place of the error it wraps. It still wraps that
// error, so a mutation that may have landed stays an unknown outcome.
type disconnectedError struct {
	serial string
	err    error
}

func (e *disconnectedError) Error() string {
	message := "the phone " + e.serial + " is disconnected (cable unplugged, Wi-Fi lost, or USB debugging turned off). Reconnect it, run done and reserve again."
	if errors.Is(e.err, protocol.ErrNotSent) {
		return protocol.ErrNotSent.Error() + ": " + message
	}
	return message
}

func (e *disconnectedError) Unwrap() error { return e.err }

// explainDisconnect says that the phone is gone, if it is.
func (a *androidBackend) explainDisconnect(err error) error {
	if !a.disconnected() {
		return err
	}
	return &disconnectedError{serial: a.serial, err: err}
}

func (a *androidBackend) callPhone(ctx context.Context, r protocol.Command) (protocol.Result, error) {
	// These reach the phone through adb, so the helper is asked first whether the phone is usable.
	// The helper checks its own input and reads.
	if r.Op == "open" || r.Op == "relaunch" || r.Op == "install" {
		if _, err := a.helper.input(ctx, "check"); err != nil {
			if !errors.Is(err, protocol.ErrNotSent) && !errors.Is(err, protocol.ErrBackendStopped) {
				err = fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
			}
			return protocol.Result{}, a.explainDisconnect(err)
		}
	}
	result, err := a.call(ctx, r)
	if err == nil || ctx.Err() != nil {
		return result, err
	}
	if strings.Contains(err.Error(), "INJECT_EVENTS") {
		return result, fmt.Errorf("%w\nThe phone refused input from adb. On Xiaomi, Redmi and POCO, turn on \"USB debugging (Security settings)\" in Developer options", err)
	}
	return result, a.explainDisconnect(err)
}

// launchPhone starts the app's launcher activity. monkey, which emulators use, also turns
// auto-rotate on, which is not ours to change on someone's phone.
func (a *androidBackend) launchPhone(ctx context.Context, app string) error {
	const launcher = "-a android.intent.action.MAIN -c android.intent.category.LAUNCHER "
	resolved, err := a.run(ctx, "shell", "cmd package resolve-activity --brief "+launcher+app)
	if err != nil {
		return err
	}
	lines := strings.Fields(string(resolved))
	if len(lines) == 0 || !strings.HasPrefix(lines[len(lines)-1], app+"/") {
		return fmt.Errorf("app %q has no single launcher activity on %s", app, a.serial)
	}
	activity := "'" + strings.ReplaceAll(lines[len(lines)-1], "'", `'\''`) + "'"
	started, err := a.run(ctx, "shell", "am start "+launcher+"-n "+activity+" 2>&1")
	if err != nil {
		return err
	}
	if strings.Contains(string(started), "Error") {
		return fmt.Errorf("Android did not confirm that %s was opened", app)
	}
	return nil
}
