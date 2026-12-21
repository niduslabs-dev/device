package android

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"niduslabs.dev/device/internal/recorder"
)

const (
	// traceDevicePrefix is in the folder where adb's shell and perfetto may both write.
	traceDevicePrefix = "/data/misc/perfetto-traces/nidus-device-trace-"
	// traceStarted is a line that no error message contains.
	traceStarted      = "nidus-trace-started"
	traceStartTimeout = 15 * time.Second
	traceStopWait     = 30 * time.Second
	// traceLimit ends a trace by itself if nothing on the device is left to end it. It is longer
	// than a tap with a trace can take.
	traceLimit = 70 * time.Second
)

// traceConfig records what the opened app, the threads and the display did. It must not contain a
// single quote, because the device's shell gets it inside a pair of them.
const traceConfig = `buffers { size_kb: 65536 fill_policy: RING_BUFFER }
buffers { size_kb: 8192 fill_policy: RING_BUFFER }
data_sources { config { name: "linux.ftrace" target_buffer: 0 ftrace_config {
  ftrace_events: "sched/sched_switch"
  ftrace_events: "sched/sched_waking"
  ftrace_events: "sched/sched_wakeup_new"
  ftrace_events: "sched/sched_process_exit"
  ftrace_events: "sched/sched_process_free"
  ftrace_events: "task/task_newtask"
  ftrace_events: "task/task_rename"
  ftrace_events: "power/cpu_frequency"
  ftrace_events: "power/cpu_idle"
  ftrace_events: "power/suspend_resume"
  ftrace_events: "binder/binder_transaction"
  ftrace_events: "binder/binder_transaction_received"
  ftrace_events: "binder/binder_set_priority"
  ftrace_events: "binder/binder_lock"
  ftrace_events: "binder/binder_locked"
  ftrace_events: "binder/binder_unlock"
  ftrace_events: "ftrace/print"
  atrace_categories: "am"
  atrace_categories: "wm"
  atrace_categories: "gfx"
  atrace_categories: "view"
  atrace_categories: "sm"
  atrace_categories: "rs"
  atrace_categories: "hal"
  atrace_categories: "input"
  atrace_categories: "res"
  atrace_categories: "binder_driver"
  atrace_categories: "dalvik"
  atrace_categories: "pm"
  atrace_apps: "%s"
} } }
data_sources { config { name: "linux.process_stats" target_buffer: 1 process_stats_config { scan_all_processes_on_start: true proc_stats_poll_ms: 1000 } } }
data_sources { config { name: "android.surfaceflinger.frametimeline" target_buffer: 1 } }
data_sources { config { name: "linux.sys_stats" target_buffer: 1 sys_stats_config { cpufreq_period_ms: 250 } } }
duration_ms: %d
`

// traceScript runs on the device behind recordWrapper, with the trace's path as f. With
// --background-wait perfetto prints its process id and returns once every data source has started.
// It can also return without an error when the trace has already failed, so the process is checked
// too. The trace is kept only if a line arrives. End of input means nobody wants it anymore.
//
// Android may not let adb's shell signal perfetto with 0, so only "No such process" means it ended.
const traceScript = `trap '' HUP
alive() {
  case $(kill -0 $pid 2>&1) in *"No such process"*) return 1 ;; esac
}
pid=$(echo '%s' | perfetto -c - --txt --background-wait -o $f)
started=$?
case $pid in ''|*[!0-9]*) rm -f $f; exit 1 ;; esac
if [ $started -ne 0 ] || ! alive; then
  kill -TERM $pid 2>/dev/null
  rm -f $f
  echo "perfetto did not start tracing (exit status $started)"
  exit 1
fi
echo ` + traceStarted + `
read -r _
keep=$?
kill -TERM $pid 2>/dev/null
n=0
while alive; do
  if [ $n -ge 200 ]; then
    kill -9 $pid
    keep=1
    echo "perfetto did not finish the trace in time"
    break
  fi
  n=$((n+1))
  sleep 0.1
done
[ $keep -eq 0 ] || { rm -f $f; exit 1; }`

// traceClearScript ends a trace that an earlier session left running and deletes its file. Other
// traces are not touched.
const traceClearScript = `for p in $(pidof perfetto); do
  grep -q ` + traceDevicePrefix + ` /proc/$p/cmdline 2>/dev/null && kill -TERM $p
done
rm -f ` + traceDevicePrefix + `*`

// startTrace returns once the device is tracing. The trace goes to path when it is stopped.
func (a *androidBackend) startTrace(ctx context.Context, path string) (*recorder.Recording, error) {
	if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("there is no folder %s for the trace", filepath.Dir(path))
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil, fmt.Errorf("%s is a folder. --trace takes a file", path)
	}
	// The ADB server outlives the trace, so it must not start as one of its children.
	if _, err := a.run(ctx, "get-state"); err != nil {
		return nil, err
	}
	script := fmt.Sprintf(traceScript, fmt.Sprintf(traceConfig, a.app, traceLimit.Milliseconds()))
	remote := traceDevicePrefix + strings.ToLower(rand.Text())
	command := exec.Command("/bin/sh", "-c", recordWrapper, "sh", a.serial, remote, path, script)
	command.ExtraFiles = []*os.File{a.lock}
	ctx, cancel := context.WithTimeout(ctx, traceStartTimeout)
	defer cancel()
	return recorder.Start(ctx, command, traceStarted)
}

func saveTrace(trace *recorder.Recording, path string) error {
	if err := trace.Stop(traceStopWait); err != nil {
		return err
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		return errors.New("the device wrote no trace")
	}
	return nil
}
