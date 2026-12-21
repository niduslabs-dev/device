// Package recorder runs a screen recording behind a process that stops it when told to, or when
// its owner goes away.
package recorder

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Recording is a running recorder. Its command must announce itself on stdout or stderr, read one
// line from stdin, finalize the video when that line or end of input arrives, and exit.
type Recording struct {
	// Started is the line of output that the start was read from.
	Started string
	stdin   *os.File
	exited  chan struct{}
	err     error
	mu      sync.Mutex
	output  []string
}

const outputLines = 6

// Start runs the command and returns once a line of its output contains started. If the calling
// process dies, the command's stdin closes.
func Start(ctx context.Context, command *exec.Cmd, started string) (*Recording, error) {
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		inRead.Close()
		inWrite.Close()
		return nil, err
	}
	command.Stdin, command.Stdout, command.Stderr = inRead, outWrite, outWrite
	// Terminal signals go to the owner, which stops the recording in order.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = command.Start()
	inRead.Close()
	outWrite.Close()
	if err != nil {
		inWrite.Close()
		outRead.Close()
		return nil, fmt.Errorf("start the recorder: %w", err)
	}
	r := &Recording{stdin: inWrite, exited: make(chan struct{})}
	ready := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(outRead)
		announced := false
		for scanner.Scan() {
			line := scanner.Text()
			r.mu.Lock()
			r.output = append(r.output, line)
			if len(r.output) > outputLines {
				r.output = r.output[1:]
			}
			r.mu.Unlock()
			if !announced && strings.Contains(line, started) {
				announced, r.Started = true, line
				close(ready)
			}
		}
		io.Copy(io.Discard, outRead)
		outRead.Close()
		r.err = command.Wait()
		close(r.exited)
	}()
	select {
	case <-ready:
		return r, nil
	case <-r.exited:
		inWrite.Close()
		return nil, fmt.Errorf("the recorder exited before it started: %s", r.tail())
	case <-ctx.Done():
		inWrite.Close()
		return nil, fmt.Errorf("the recorder did not start: %w: %s", ctx.Err(), r.tail())
	}
}

func (r *Recording) tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.output, "\n")
}

// Said reports whether one of the last lines of a recorder that has exited contains text.
func (r *Recording) Said(text string) bool { return strings.Contains(r.tail(), text) }

// Discard closes the recorder's input without telling it to keep anything, and waits for it to exit.
func (r *Recording) Discard(wait time.Duration) {
	r.stdin.Close()
	select {
	case <-r.exited:
	case <-time.After(wait):
	}
}

// Stop tells the recorder to finalize the video and waits for it to exit.
func (r *Recording) Stop(wait time.Duration) error {
	_, writeErr := io.WriteString(r.stdin, "keep\n")
	r.stdin.Close()
	select {
	case <-r.exited:
	case <-time.After(wait):
		return errors.New("the recorder did not stop in time")
	}
	if writeErr != nil || r.err != nil {
		return fmt.Errorf("the recorder stopped early: %s", r.tail())
	}
	return nil
}
