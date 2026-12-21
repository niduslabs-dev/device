package protocol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const (
	recordStartTimeout = 20 * time.Second
	recordStopTimeout  = 60 * time.Second
)

// record starts or stops the backend's screen recording. It leaves the printed screen's refs alone.
func (e *Executor) record(ctx context.Context, request Request) Response {
	timeout := recordStartTimeout
	if request.Op == "record-stop" {
		timeout = recordStopTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := e.Backend.Call(ctx, Command{Op: request.Op, Path: request.Path})
	switch {
	case errors.Is(err, ErrBackendStopped):
		return failure("backend_stopped", "%v", err)
	case err != nil:
		return failure("record_failed", "%v", err)
	}
	if request.Op == "record-start" {
		return Response{Result: Result{Text: strings.TrimSuffix("Recording to "+request.Path+"\n"+result.Note, "\n")}}
	}
	if request.Path != "" && request.Path != result.Path {
		if err := moveFile(result.Path, request.Path); err != nil {
			return failure("record_failed", "the recording was saved to %s, but could not be moved to %s: %v", result.Path, request.Path, err)
		}
		result.Path = request.Path
	}
	return Response{Result: Result{Path: result.Path, Note: result.Note}}
}

// moveFile renames, or copies when the two paths are on different volumes.
func moveFile(from, to string) error {
	if os.Rename(from, to) == nil {
		return nil
	}
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		return errors.Join(err, target.Close(), os.Remove(to))
	}
	if err := target.Close(); err != nil {
		return fmt.Errorf("write %s: %w", to, err)
	}
	return os.Remove(from)
}
