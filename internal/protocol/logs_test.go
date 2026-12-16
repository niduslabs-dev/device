package protocol

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLogsAreBounded(t *testing.T) {
	var lines []string
	for index := range maxLogLines + 50 {
		lines = append(lines, fmt.Sprintf("line %d", index))
	}
	got := strings.Split(boundLog(strings.Join(lines, "\n")), "\n")
	if len(got) != maxLogLines+1 || !strings.HasPrefix(got[0], "(50 earlier lines") || got[len(got)-1] != lines[len(lines)-1] {
		t.Fatalf("got %d lines, first %q, last %q", len(got), got[0], got[len(got)-1])
	}
	long := boundLog(strings.Repeat("₹", maxLogLine))
	if len(long) > maxLogLine+len("…") || !utf8.ValidString(long) {
		t.Fatalf("long line was cut to %d bytes, valid %v", len(long), utf8.ValidString(long))
	}
	if boundLog("\n") != "(no log lines from the app in that time)" {
		t.Fatal("an empty log says nothing")
	}
}

func TestLogsKeepTheRefs(t *testing.T) {
	backend := &screenBackend{screen: []Element{{Role: "button", Label: "Save", X: 1, Y: 1, Width: 100, Height: 40}}}
	executor := &Executor{Backend: backend}
	ref := executor.Execute(context.Background(), Request{Op: "see"}).Elements[0].Ref
	executor.Execute(context.Background(), Request{Op: "logs", Last: time.Minute})
	if _, ok := executor.resolve(ref); !ok {
		t.Fatal("reading logs dropped the refs")
	}
}
