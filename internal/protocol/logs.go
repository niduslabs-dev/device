package protocol

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultLogs = time.Minute
	MaxLogs     = time.Hour
	logsTimeout = 30 * time.Second
	maxLogLines = 200
	maxLogLine  = 400
)

// boundLog keeps the newest lines of a log, each cut to a readable length.
func boundLog(text string) string {
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return "(no log lines from the app in that time)"
	}
	lines := strings.Split(text, "\n")
	var out []string
	if left := len(lines) - maxLogLines; left > 0 {
		out = append(out, fmt.Sprintf("(%d earlier lines left out. Use a shorter --last.)", left))
		lines = lines[left:]
	}
	for _, line := range lines {
		if len(line) > maxLogLine {
			cut := maxLogLine
			for !utf8.RuneStart(line[cut]) {
				cut--
			}
			line = line[:cut] + "…"
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
