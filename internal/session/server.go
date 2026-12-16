package session

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	maxRequestBytes = 1 << 20
	readTimeout     = 3 * time.Second
	responseTimeout = protocol.OpenTimeout + 30*time.Second
	shutdownTimeout = responseTimeout + 5*time.Second
	idleCheckLimit  = time.Second
)

type runner struct {
	opMu     sync.Mutex
	viewMu   sync.Mutex
	view     Status
	executor protocol.Executor
	token    string
	idle     time.Duration
	release  chan struct{}
	// ended is called once, with how the session ended, when release begins.
	ended func(how string)
}

func (r *runner) serve(ctx context.Context, ln net.Listener, ownerRecord string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("POST /call", r.call)
	mux.HandleFunc("POST /release", r.releaseHandler)
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: readTimeout, ReadTimeout: readTimeout,
		WriteTimeout: responseTimeout, IdleTimeout: readTimeout,
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(ln) }()
	go r.expireWhenIdle()
	var serveErr error
	serverStopped := false
	select {
	case <-ctx.Done():
	case <-r.release:
	case serveErr = <-served:
		serverStopped = true
	}
	view := r.beginRelease(endedStopped)
	recordErr := writeOwner(ownerRecord, view)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}
	if !serverStopped {
		serveErr = <-served
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	// Wait for the active operation, which can outlive a forced connection close.
	r.opMu.Lock()
	r.opMu.Unlock()
	return errors.Join(serveErr, recordErr, shutdownErr)
}

func (r *runner) expireWhenIdle() {
	if r.idle <= 0 {
		return
	}
	ticker := time.NewTicker(min(idleCheckLimit, r.idle/10))
	defer ticker.Stop()
	for {
		select {
		case <-r.release:
			return
		case now := <-ticker.C:
			r.viewMu.Lock()
			if !r.view.Busy && now.Round(0).Sub(r.view.Acted) >= r.idle {
				r.beginReleaseLocked(endedExpired)
			}
			r.viewMu.Unlock()
		}
	}
}

func (r *runner) authorized(w http.ResponseWriter, q *http.Request) bool {
	if subtle.ConstantTimeCompare([]byte(q.Header.Get("Authorization")), []byte("Bearer "+r.token)) != 1 {
		writeJSON(w, http.StatusUnauthorized, failed("unauthorized", "this session does not own the device"))
		return false
	}
	return true
}

func (r *runner) releaseHandler(w http.ResponseWriter, q *http.Request) {
	if !r.authorized(w, q) {
		return
	}
	r.beginRelease(endedDone)
	writeJSON(w, http.StatusAccepted, protocol.Response{})
}

// beginRelease stops new calls from starting and tells serve to shut down.
func (r *runner) beginRelease(how string) Status {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	r.beginReleaseLocked(how)
	return r.view
}

func (r *runner) beginReleaseLocked(how string) {
	if r.view.Op == opReleasing {
		return
	}
	r.view.Op = opReleasing
	if r.ended != nil {
		r.ended(how)
	}
	close(r.release)
}

func (r *runner) status(w http.ResponseWriter, _ *http.Request) {
	r.viewMu.Lock()
	view := r.view
	r.viewMu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

// startOperation claims the runner for one call. It fails while another call runs or after release began.
func (r *runner) startOperation(op string) bool {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op == opReleasing || !r.opMu.TryLock() {
		return false
	}
	r.view.Op, r.view.Busy, r.view.Acted = op, true, time.Now().Round(0)
	return true
}

func (r *runner) finishOperation() {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op != opReleasing {
		r.view.Op = opReady
	}
	r.view.Busy, r.view.Acted = false, time.Now().Round(0)
	r.opMu.Unlock()
}

func (r *runner) call(w http.ResponseWriter, q *http.Request) {
	if !r.authorized(w, q) {
		return
	}
	req, err := protocol.DecodeRequest(http.MaxBytesReader(w, q.Body, maxRequestBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, failed("invalid_request", err.Error()))
		return
	}
	if !r.startOperation(req.Op) {
		writeJSON(w, http.StatusConflict, failed("call_running", "Another call in this session is still running. Nothing was sent."))
		return
	}
	defer r.finishOperation()
	// A caller that goes away does not interrupt an action halfway.
	response := r.executor.Execute(context.WithoutCancel(q.Context()), req)
	status := http.StatusOK
	if response.Failure != nil {
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, response)
}

func failed(code, message string) protocol.Response {
	return protocol.Response{Failure: &protocol.Failure{Code: code, Message: message}}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
