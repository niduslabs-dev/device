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
	responseTimeout = readTimeout + protocol.OpenTimeout + 5*time.Second
	shutdownTimeout = responseTimeout + 5*time.Second
)

type runner struct {
	opMu     sync.Mutex
	viewMu   sync.Mutex
	view     statusView
	executor protocol.Executor
	token    string
	release  chan struct{}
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
	var serveErr error
	serverStopped := false
	select {
	case <-ctx.Done():
	case <-r.release:
	case serveErr = <-served:
		serverStopped = true
	}
	view := r.beginRelease()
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

func (r *runner) authorized(w http.ResponseWriter, q *http.Request) bool {
	if subtle.ConstantTimeCompare([]byte(q.Header.Get("Authorization")), []byte("Bearer "+r.token)) != 1 {
		writeJSON(w, http.StatusUnauthorized, protocol.Failure{Code: "unauthorized", Error: "invalid NIDUS_DEVICE_TOKEN"})
		return false
	}
	return true
}

func (r *runner) releaseHandler(w http.ResponseWriter, q *http.Request) {
	if !r.authorized(w, q) {
		return
	}
	r.beginRelease()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

// beginRelease stops new calls from starting and tells serve to shut down.
func (r *runner) beginRelease() statusView {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op != "releasing" {
		r.view.Op = "releasing"
		close(r.release)
	}
	return r.view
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
	if r.view.Op == "releasing" || !r.opMu.TryLock() {
		return false
	}
	r.view.Op, r.view.Busy = op, true
	return true
}

func (r *runner) finishOperation() {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op != "releasing" {
		r.view.Op = "ready"
	}
	r.view.Busy = false
	r.opMu.Unlock()
}

func (r *runner) call(w http.ResponseWriter, q *http.Request) {
	if !r.authorized(w, q) {
		return
	}
	req, err := protocol.DecodeRequest(http.MaxBytesReader(w, q.Body, maxRequestBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.Failure{Code: "invalid_request", Error: err.Error()})
		return
	}
	if !r.startOperation(req.Op) {
		writeJSON(w, http.StatusConflict, protocol.Failure{Code: "busy", Error: ErrBusy.Error()})
		return
	}
	defer r.finishOperation()
	result, failed := r.executor.Execute(q.Context(), req)
	if failed != nil {
		writeJSON(w, http.StatusUnprocessableEntity, failed)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
