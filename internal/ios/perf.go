package ios

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const perfWindow = time.Second

// perf reads the app's process from macOS, which is where a simulator app runs.
func (b *iosBackend) perf(ctx context.Context) (protocol.Result, error) {
	if b.app == "" {
		return protocol.Result{}, errors.New("open an app first")
	}
	listed, err := b.simctl(ctx, "spawn", b.device, "launchctl", "list").Output()
	if err != nil {
		return protocol.Result{}, fmt.Errorf("list the simulator's processes: %w", err)
	}
	pid := appPID(string(listed), b.app)
	if pid == "" {
		return protocol.Result{Text: b.app + " is not running"}, nil
	}
	before, beforeOK := processStat(ctx, pid)
	start := time.Now()
	select {
	case <-time.After(perfWindow):
	case <-ctx.Done():
		return protocol.Result{}, ctx.Err()
	}
	after, afterOK := processStat(ctx, pid)
	cpu, memory := "not available", "not available"
	if beforeOK && afterOK {
		cpu = fmt.Sprintf("%.0f%% of one core, over 1 s", float64(after.cpu-before.cpu)*100/float64(time.Since(start)))
	}
	if afterOK {
		memory = fmt.Sprintf("%d MB (resident)", after.residentKB/1024)
	}
	return protocol.Result{Text: fmt.Sprintf("app     %s\ncpu     %s\nmemory  %s\nframes  not available on the iOS Simulator", b.app, cpu, memory)}, nil
}

// appPID finds the app's process in launchctl's list, whose rows are: pid, status, label.
func appPID(listed, bundle string) string {
	for _, line := range strings.Split(listed, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && strings.HasPrefix(fields[2], "UIKitApplication:"+bundle+"[") {
			if _, err := strconv.Atoi(fields[0]); err == nil {
				return fields[0]
			}
		}
	}
	return ""
}

type stat struct {
	cpu        time.Duration
	residentKB int
}

func processStat(ctx context.Context, pid string) (stat, bool) {
	output, err := exec.CommandContext(ctx, "ps", "-o", "rss=,time=", "-p", pid).Output()
	if err != nil {
		return stat{}, false
	}
	return parseStat(string(output))
}

// parseStat reads ps's resident kilobytes and CPU time, which is minutes:seconds.hundredths.
func parseStat(output string) (stat, bool) {
	fields := strings.Fields(output)
	if len(fields) != 2 {
		return stat{}, false
	}
	resident, err := strconv.Atoi(fields[0])
	if err != nil {
		return stat{}, false
	}
	minutes, seconds, found := strings.Cut(fields[1], ":")
	if !found {
		return stat{}, false
	}
	cpu, err := time.ParseDuration(minutes + "m" + seconds + "s")
	return stat{cpu: cpu, residentKB: resident}, err == nil
}
