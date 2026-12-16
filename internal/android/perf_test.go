package android

import "testing"

func TestPerfReport(t *testing.T) {
	output := `pid 4321 100
4321 (my app) S 1 1 0 0 -1 0 0 0 0 0 150 50 0 0 20 0 1 0 0 0 0
4321 (my app) R 1 1 0 0 -1 0 0 0 0 0 220 67 0 0 20 0 1 0 0 0 0
           TOTAL PSS:    51200            TOTAL RSS:   120000       TOTAL SWAP PSS:        0
Total frames rendered: 200
Janky frames: 15 (7.50%)
Janky frames (legacy): 40 (20.00%)
`
	want := "app     com.example.app\ncpu     87% of one core, over 1 s\nmemory  50 MB (PSS)\nframes  200 drawn, 15 janky (7.5%), since the app started or the last perf"
	if got := perfReport("com.example.app", output); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestPerfReportDoesNotInventNumbers(t *testing.T) {
	want := "app     com.example.app\ncpu     not available\nmemory  not available\nframes  not available"
	if got := perfReport("com.example.app", "pid 4321 100\n"); got != want {
		t.Fatalf("got:\n%s", got)
	}
	if got := perfReport("com.example.app", "stopped\n"); got != "com.example.app is not running" {
		t.Fatalf("got %q", got)
	}
}
