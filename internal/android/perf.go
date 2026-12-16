package android

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"niduslabs.dev/device/internal/protocol"
)

// perfScript prints the process's CPU ticks before and after a second, its memory and its frame
// counts, then resets the frame counts for the next reading.
const perfScript = `pid=$(pidof -s %[1]s) || { echo stopped; exit 0; }
echo "pid $pid $(getconf CLK_TCK)"
cat /proc/$pid/stat
sleep 1
cat /proc/$pid/stat
dumpsys meminfo $pid | grep -E 'TOTAL( PSS)?:'
dumpsys gfxinfo %[1]s | grep -E '^ *(Total frames rendered|Janky frames):'
dumpsys gfxinfo %[1]s reset >/dev/null`

func (a *androidBackend) perf(ctx context.Context) (protocol.Result, error) {
	if a.app == "" {
		return protocol.Result{}, errors.New("open an app first")
	}
	output, err := a.run(ctx, "shell", fmt.Sprintf(perfScript, a.app))
	if err != nil {
		return protocol.Result{}, fmt.Errorf("read the app's performance: %w", err)
	}
	return protocol.Result{Text: perfReport(a.app, string(output))}, nil
}

var (
	pssLine   = regexp.MustCompile(`TOTAL(?: PSS)?:\s+(\d+)`)
	totalLine = regexp.MustCompile(`Total frames rendered:\s+(\d+)`)
	jankLine  = regexp.MustCompile(`(?m)^\s*Janky frames:\s+(\d+)`)
)

// cpuTicks reads utime plus stime from a /proc/<pid>/stat line.
func cpuTicks(line string) (int, bool) {
	// The process name is in parentheses and may contain spaces.
	end := strings.LastIndexByte(line, ')')
	if end < 0 {
		return 0, false
	}
	fields := strings.Fields(line[end+1:])
	const utime, stime = 11, 12
	if len(fields) <= stime {
		return 0, false
	}
	user, userErr := strconv.Atoi(fields[utime])
	system, systemErr := strconv.Atoi(fields[stime])
	return user + system, userErr == nil && systemErr == nil
}

func perfReport(app, output string) string {
	if strings.TrimSpace(output) == "stopped" {
		return app + " is not running"
	}
	cpu, memory, frames := "not available", "not available", "not available"
	lines := strings.Split(output, "\n")
	if len(lines) >= 3 {
		header := strings.Fields(lines[0])
		before, beforeOK := cpuTicks(lines[1])
		after, afterOK := cpuTicks(lines[2])
		if len(header) == 3 && beforeOK && afterOK {
			if hz, err := strconv.Atoi(header[2]); err == nil && hz > 0 {
				cpu = fmt.Sprintf("%d%% of one core, over 1 s", (after-before)*100/hz)
			}
		}
	}
	if match := pssLine.FindStringSubmatch(output); match != nil {
		kilobytes, _ := strconv.Atoi(match[1])
		memory = fmt.Sprintf("%d MB (PSS)", kilobytes/1024)
	}
	total, janky := totalLine.FindStringSubmatch(output), jankLine.FindStringSubmatch(output)
	if total != nil && janky != nil {
		drawn, _ := strconv.Atoi(total[1])
		late, _ := strconv.Atoi(janky[1])
		if drawn == 0 {
			frames = "none drawn since the app started or the last perf"
		} else {
			frames = fmt.Sprintf("%d drawn, %d janky (%.1f%%), since the app started or the last perf", drawn, late, float64(late)*100/float64(drawn))
		}
	}
	return fmt.Sprintf("app     %s\ncpu     %s\nmemory  %s\nframes  %s", app, cpu, memory, frames)
}
