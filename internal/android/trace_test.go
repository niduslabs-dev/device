package android

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// fakePerfetto stands in for perfetto on the device. Like the real one it prints its process id and
// returns while another process goes on tracing until SIGTERM. PERFETTO_MODE makes it fail.
const fakePerfetto = `#!/bin/sh
for a in "$@"; do f=$a; done
cat > "$FAKE/config"
[ "$PERFETTO_MODE" = refused ] && { echo "The trace config is invalid, bailing out." >&2; exit 1; }
printf partial > "$f"
if [ "$PERFETTO_MODE" = dead ]; then echo 999999; exit 0; fi
sh -c 'trap "printf trace > \"$1\"; exit 0" TERM; : > "$FAKE/ready"; while :; do sleep 0.05; done' sh "$f" >/dev/null 2>&1 </dev/null &
echo $!
echo $! > "$FAKE/perfetto-pid"
until [ -f "$FAKE/ready" ]; do sleep 0.02; done
`

// tracingAndroid is measuringAndroid whose adb runs traceScript on this computer, with the device's
// folder for traces under the returned directory.
func tracingAndroid(t *testing.T) (*androidBackend, string) {
	t.Helper()
	a, directory := measuringAndroid(t)
	adb := filepath.Join(directory, "adb")
	script, err := os.ReadFile(adb)
	if err != nil {
		t.Fatal(err)
	}
	device := `case "$3 $4" in
"shell -T") case "$5" in *perfetto*) echo trace-start >> "$d/requests"; exec sh -c "$(printf '%s' "$5" | sed "1s#=/data/misc/perfetto-traces#=$d#")" ;; esac ;;
"pull "*) [ -n "$PULL_FAILS" ] && exit 1; exec cp "$d/$(basename "$4")" "$5" ;;
"shell rm -f "*) echo trace-removed >> "$d/requests"; rm -f "$d/$(basename "$4")"; exit 0 ;;
esac
`
	changed := strings.Replace(string(script), `case "$3 $4" in`, device+`case "$3 $4" in`, 1)
	for name, content := range map[string]string{"adb": changed, "perfetto": fakePerfetto, "frames": twice(window("app/Main", columns13, drawn(20, 85, 0)))} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", directory+":/usr/bin:/bin")
	t.Setenv("FAKE", directory)
	return a, directory
}

// checkTraceGone fails if perfetto still runs or its file is still on the fake device.
func checkTraceGone(t *testing.T, directory string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(directory, "nidus-device-trace-*")); len(left) > 0 {
		t.Fatalf("left on the device: %v", left)
	}
	if pid, err := os.ReadFile(filepath.Join(directory, "perfetto-pid")); err == nil {
		if exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run() == nil {
			t.Fatal("perfetto is still running")
		}
	}
}

func requestsOf(t *testing.T, directory string) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(directory, "requests"))
	return strings.Join(strings.Fields(string(data)), " ")
}

func TestTraceGoesAroundTheTap(t *testing.T) {
	for _, test := range []struct {
		frames   bool
		requests string
	}{
		{requests: "trace-start timed-tap trace-removed"},
		{frames: true, requests: "refresh-rate trace-start timed-tap dumpsys refresh-rate trace-removed"},
	} {
		a, directory := tracingAndroid(t)
		path := filepath.Join(t.TempDir(), "a tap.pftrace")
		result, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Frames: test.frames, Trace: path})
		if err != nil || result.Trace == nil || result.Trace.Path != path || result.Trace.Unavailable != "" || (result.Frames != nil) != test.frames {
			t.Fatalf("%+v, %+v, %v", result, result.Trace, err)
		}
		if data, _ := os.ReadFile(path); string(data) != "trace" {
			t.Fatalf("trace = %q", data)
		}
		if got := requestsOf(t, directory); got != test.requests {
			t.Fatalf("requests: %s", got)
		}
		config, _ := os.ReadFile(filepath.Join(directory, "config"))
		if !strings.Contains(string(config), `atrace_apps: "com.example.app"`) || strings.Contains(string(config), "%!") {
			t.Fatalf("config:\n%s", config)
		}
		checkTraceGone(t, directory)
	}
}

func TestTraceThatDoesNotStartSendsNoTap(t *testing.T) {
	for mode, message := range map[string]string{"refused": "The trace config is invalid", "dead": "perfetto did not start tracing"} {
		a, directory := tracingAndroid(t)
		t.Setenv("PERFETTO_MODE", mode)
		path := filepath.Join(t.TempDir(), "t.pftrace")
		_, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Trace: path})
		if !errors.Is(err, protocol.ErrNotSent) || !strings.Contains(err.Error(), message) {
			t.Fatalf("%s: %v", mode, err)
		}
		if strings.Contains(requestsOf(t, directory), "timed-tap") {
			t.Fatalf("%s: the tap was sent", mode)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: a file was left at the path", mode)
		}
		checkTraceGone(t, directory)
	}
}

func TestTraceNeedsAFileItCanWrite(t *testing.T) {
	a, directory := tracingAndroid(t)
	for _, path := range []string{directory, filepath.Join(directory, "missing", "t.pftrace")} {
		if _, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Trace: path}); !errors.Is(err, protocol.ErrNotSent) {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if got := requestsOf(t, directory); got != "" {
		t.Fatalf("requests: %s", got)
	}
}

func TestTapOutlivesATraceThatIsNotSaved(t *testing.T) {
	a, directory := tracingAndroid(t)
	t.Setenv("PULL_FAILS", "1")
	result, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Trace: filepath.Join(t.TempDir(), "t.pftrace")})
	if err != nil || result.Trace == nil || result.Trace.Unavailable == "" || result.Trace.Path != "" {
		t.Fatalf("%+v, %v", result.Trace, err)
	}
	if strings.Count(requestsOf(t, directory), "timed-tap") != 1 {
		t.Fatal("the tap was not sent once")
	}
	checkTraceGone(t, directory)
}

func TestTraceOfATapThatWasNotSentIsThrownAway(t *testing.T) {
	a, directory := tracingAndroid(t)
	a.helper.stdin.Close()
	<-a.helper.exited
	path := filepath.Join(t.TempDir(), "t.pftrace")
	if _, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Trace: path}); !errors.Is(err, protocol.ErrBackendStopped) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a trace was saved")
	}
	checkTraceGone(t, directory)
}

func TestTraceStopsWhenItsSessionIsKilled(t *testing.T) {
	a, directory := tracingAndroid(t)
	path := filepath.Join(t.TempDir(), "t.pftrace")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	script := fmt.Sprintf(traceScript, fmt.Sprintf(traceConfig, a.app, traceLimit.Milliseconds()))
	// Empty input is what the wrapper reads once its session's process is gone.
	command := exec.CommandContext(ctx, "/bin/sh", "-c", recordWrapper, "sh", a.serial, traceDevicePrefix+"killed", path, script)
	output, err := command.CombinedOutput()
	if err == nil || ctx.Err() != nil || !strings.Contains(string(output), traceStarted) {
		t.Fatalf("%v: %s", err, output)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a trace was saved")
	}
	checkTraceGone(t, directory)
}

func TestTraceScriptsParse(t *testing.T) {
	if strings.Contains(traceConfig, "'") {
		t.Fatal("the config would end its own quotes")
	}
	for _, script := range []string{fmt.Sprintf(traceScript, "config"), helperClearScript + "\n" + phoneRecordClearScript + "\n" + traceClearScript} {
		if output, err := exec.Command("/bin/sh", "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
	}
}
