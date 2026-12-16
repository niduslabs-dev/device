package protocol

import (
	"context"
	"errors"
	"time"
)

// installTimeout leaves room to answer before the session's own response timeout.
const installTimeout = OpenTimeout + 20*time.Second

// install puts an app build on the device. A backend wraps ErrNotSent when nothing was installed.
func (e *Executor) install(ctx context.Context, path string) Response {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	result, err := e.Backend.Call(ctx, Command{Op: "install", Path: path})
	switch {
	case err == nil:
		// Replacing an app stops it, so the printed screen may be gone.
		e.forget()
		return Response{Result: Result{Text: result.Text}}
	case errors.Is(err, ErrBackendStopped):
		return failure("backend_stopped", "%v", err)
	case errors.Is(err, ErrNotSent):
		return failure("install_failed", "%v", err)
	}
	e.forget()
	return failure("outcome_unknown", "the app may or may not have been installed: %v", err)
}
