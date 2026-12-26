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
	"niduslabs.dev/device/internal/trail"
)

const (
	maxRequestBytes = 1 << 20
	readTimeout     = 3 * time.Second
	responseTimeout = protocol.OpenTimeout + 30*time.Second
	// flowTimeout leaves the last step of a flow, started just inside its limit, and the read after it
	// their whole time.
	flowTimeout     = protocol.MaxFlowLength + responseTimeout
	shutdownTimeout = responseTimeout + 5*time.Second
	idleCheckLimit  = time.Second
)

type runner struct {
	opMu     sync.Mutex
	viewMu   sync.Mutex
	view     Status
	executor protocol.Executor
	// trail saves the current session's steps, or is nil. opMu guards it.
	trail *trail.Writer
	token string
	// idle is how long the current session may go without a call. viewMu guards it.
	idle    time.Duration
	release chan struct{}
	// waitedIdle is that time while someone waits for the device, whose lock is at lockpath. With 0
	// the queue is not looked at.
	waitedIdle time.Duration
	lockpath   string
	// queue and recording, when the running recording started, belong to the current session too.
	// viewMu guards both.
	queue     queueWatch
	recording time.Time
	// ended records how the session ended, and endedHow is that once it has. After the cleanup it is
	// called again if there was a problem to record.
	ended       func(how, problem string)
	endedHow    string
	ownerRecord string
	// parker is the backend when it can be kept warm, for warm after done, by the build in binary.
	parker   protocol.Parker
	warm     time.Duration
	binary   string
	parkedAt time.Time
}

func (r *runner) serve(ctx context.Context, ln net.Listener, ownerRecord string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("POST /call", r.call)
	mux.HandleFunc("POST /release", r.releaseHandler)
	mux.HandleFunc("POST /adopt", r.adoptHandler)
	r.ownerRecord = ownerRecord
	if r.parker != nil {
		go r.releaseWhenCold()
	}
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
	r.viewMu.Lock()
	how := r.endedHow
	r.viewMu.Unlock()
	r.trail.Close(how)
	r.opMu.Unlock()
	return errors.Join(serveErr, recordErr, shutdownErr)
}

func (r *runner) expireWhenIdle() {
	r.viewMu.Lock()
	idle := r.idle
	r.viewMu.Unlock()
	if idle <= 0 {
		return
	}
	check := min(idleCheckLimit, idle/10)
	if r.waitedIdle > 0 {
		check = min(check, r.waitedIdle/10)
	}
	ticker := time.NewTicker(check)
	defer ticker.Stop()
	for {
		select {
		case <-r.release:
			return
		case now := <-ticker.C:
			r.viewMu.Lock()
			if r.view.Op == opReady && !r.view.Busy && now.Round(0).Sub(r.view.Acted) >= r.idle {
				r.beginReleaseLocked(endedExpired)
			}
			r.viewMu.Unlock()
			r.yieldToQueue()
		}
	}
}

// owns reports whether the header carries this session's token. The caller holds viewMu.
func (r *runner) owns(authorization string) bool {
	return r.token != "" && subtle.ConstantTimeCompare([]byte(authorization), []byte("Bearer "+r.token)) == 1
}

func (r *runner) authorized(w http.ResponseWriter, q *http.Request) bool {
	r.viewMu.Lock()
	owns := r.owns(q.Header.Get("Authorization"))
	r.viewMu.Unlock()
	if !owns {
		writeJSON(w, http.StatusUnauthorized, failed("unauthorized", "this session does not own the device"))
	}
	return owns
}

func (r *runner) releaseHandler(w http.ResponseWriter, q *http.Request) {
	if !r.authorized(w, q) {
		return
	}
	if q.URL.Query().Get("warm") != "" && r.park(q.Header.Get("Authorization")) {
		writeJSON(w, http.StatusOK, protocol.Response{})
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
	r.view.Op, r.view.Reserved = opReleasing, true
	if r.ended != nil {
		r.ended(how, "")
		r.endedHow = how
	}
	close(r.release)
}

// recordProblem adds what went wrong in the cleanup to the record of the session that ended.
func (r *runner) recordProblem(problem string) {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.ended != nil && r.endedHow != "" {
		r.ended(r.endedHow, problem)
	}
}

func (r *runner) status(w http.ResponseWriter, _ *http.Request) {
	r.viewMu.Lock()
	view := r.view
	r.viewMu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

// startOperation claims the runner for one call. It fails while another call runs or after release began.
func (r *runner) startOperation(op, authorization string) bool {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	// The token is checked again with the claim, so a call from a session that has just ended can't
	// run in the next one.
	if !r.owns(authorization) || r.view.Op == opReleasing || r.view.Op == opParking || !r.opMu.TryLock() {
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
	if !r.startOperation(req.Op, q.Header.Get("Authorization")) {
		writeJSON(w, http.StatusConflict, failed("call_running", "Another call in this session is still running. Nothing was sent."))
		return
	}
	defer r.finishOperation()
	// A caller that goes away does not interrupt an action halfway.
	started := time.Now()
	var response protocol.Response
	if req.Op == "run" {
		response = r.runFlow(w, q, req)
	} else {
		response = r.executor.Execute(context.WithoutCancel(q.Context()), req)
		r.noteRecording(req.Op, response.Failure != nil)
		r.trail.Add(trail.Call{Request: req, Response: response, Observed: r.executor.Observed(), Started: started.Round(0), Took: time.Since(started)})
	}
	status := http.StatusOK
	if response.Failure != nil {
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, response)
}

// runFlow runs a flow, which stops before its next step when its caller goes away or the session is
// released. The trail gets each step as one of its own.
func (r *runner) runFlow(w http.ResponseWriter, q *http.Request, req protocol.Request) protocol.Response {
	control := http.NewResponseController(w)
	// The server's own limits are for single calls. A read that times out would look like a caller that left.
	if err := errors.Join(control.SetReadDeadline(time.Time{}), control.SetWriteDeadline(time.Now().Add(flowTimeout))); err != nil {
		return failed("internal", "The flow could not be started, so nothing was sent.")
	}
	ctx, cancel := context.WithCancel(q.Context())
	defer cancel()
	go func() {
		select {
		case <-r.release:
			cancel()
		case <-ctx.Done():
		}
	}()
	r.executor.OnStep = func(step protocol.StepDone) {
		r.trail.Add(trail.Call{Request: step.Request, Response: step.Response, Observed: step.Observed, Started: step.Started.Round(0), Took: step.Took, FlowLine: step.Line})
	}
	defer func() { r.executor.OnStep = nil }()
	return r.executor.Execute(ctx, req)
}

func failed(code, message string) protocol.Response {
	return protocol.Response{Failure: &protocol.Failure{Code: code, Message: message}}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
