package session

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/trail"
	"niduslabs.dev/device/internal/version"
)

// A backend that can be parked is kept for defaultWarm after done, and the next use takes over its
// runner instead of starting one. The runner keeps the device lock throughout, so the handover is
// decided by the runner alone, under viewMu.
const (
	defaultWarm  = 2 * time.Minute
	warmCheck    = 200 * time.Millisecond
	parkTimeout  = 45 * time.Second
	adoptTimeout = 5 * time.Second
)

func warmTime() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("NIDUS_DEVICE_TEST_WARM")); err == nil && d > 0 {
		return d
	}
	return defaultWarm
}

// binaryKey identifies the executable this process was started from, so a runner is only handed to
// the same build of device.
func binaryKey() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %s %d %d", version.Version, path, info.Size(), info.ModTime().UnixNano())
}

type adoption struct {
	ID     string `json:"id"`
	Owner  string `json:"owner"`
	Token  string `json:"token"`
	Binary string `json:"binary"`
	// Keep is left out by default. A runner that doesn't know it is another build, so it refuses the
	// handover and the session starts cold.
	Keep time.Duration `json:"keep,omitempty"`
	// Trail is the device as the trail's settings know it.
	Trail trail.Target `json:"trail,omitzero"`
}

// adopt asks the runner behind sock to become the session in config. It reports false when there
// is no warm runner, another session got it first, or it could not be reused.
func adopt(config launch, sock string) bool {
	body, err := json.Marshal(adoption{ID: config.ID, Owner: config.Owner, Token: config.Token, Binary: binaryKey(), Keep: config.Keep, Trail: config.Trail})
	if err != nil {
		return false
	}
	status, _, err := send(sock, "POST", "/adopt", config.Token, body, adoptTimeout)
	return err == nil && status == http.StatusOK
}

// park ends the session and keeps its backend running. It reports false when the session has to be
// released in full.
func (r *runner) park(authorization string) bool {
	if r.parker == nil {
		return false
	}
	r.viewMu.Lock()
	if !r.owns(authorization) || r.view.Op != opReady || !r.opMu.TryLock() {
		r.viewMu.Unlock()
		return false
	}
	defer r.opMu.Unlock()
	r.view.Op = opParking
	r.viewMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), parkTimeout)
	defer cancel()
	if !r.parked(r.parker.Park(ctx)) {
		return false
	}
	r.trail.Close(endedDone)
	r.trail = nil
	return true
}

// parked makes the device free after a Park that returned err. If it can't, the runner is released.
func (r *runner) parked(err error) bool {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if err != nil || r.view.Op != opParking {
		r.beginReleaseLocked(endedDone)
		return false
	}
	if r.ended != nil {
		r.ended(endedDone, "")
	}
	r.token, r.ended = "", nil
	parked := Status{Device: r.view.Device, Op: opWarm}
	if writeOwner(r.ownerRecord, parked) != nil {
		r.beginReleaseLocked(endedDone)
		return false
	}
	r.view, r.parkedAt = parked, time.Now().Round(0)
	return true
}

// releaseWhenCold ends a warm runner that nobody took in time, or whose backend stopped.
func (r *runner) releaseWhenCold() {
	ticker := time.NewTicker(min(warmCheck, r.warm/10))
	defer ticker.Stop()
	for {
		stopped := false
		select {
		case <-r.release:
			return
		case <-r.parker.Stopped():
			stopped = true
		case <-ticker.C:
		}
		r.viewMu.Lock()
		if r.view.Op == opWarm && (stopped || time.Now().Round(0).Sub(r.parkedAt) >= r.warm) {
			r.beginReleaseLocked(endedDone)
		}
		r.viewMu.Unlock()
		if stopped {
			time.Sleep(warmCheck)
		}
	}
}

func (r *runner) adoptHandler(w http.ResponseWriter, q *http.Request) {
	var request adoption
	if json.NewDecoder(http.MaxBytesReader(w, q.Body, maxRequestBytes)).Decode(&request) != nil ||
		request.Token == "" || request.Owner == "" || !IsID(request.ID) ||
		subtle.ConstantTimeCompare([]byte(q.Header.Get("Authorization")), []byte("Bearer "+request.Token)) != 1 {
		writeJSON(w, http.StatusBadRequest, failed("invalid_request", "incomplete session configuration"))
		return
	}
	refused := failed("not_warm", "this runner can't be taken over")

	r.viewMu.Lock()
	if r.view.Op != opWarm || !r.opMu.TryLock() {
		r.viewMu.Unlock()
		writeJSON(w, http.StatusConflict, refused)
		return
	}
	defer r.opMu.Unlock()
	now := time.Now().Round(0)
	// From here other callers see the device as taken.
	r.view = Status{Device: r.view.Device, Owner: request.Owner, Op: opStarting, Reserved: true, Since: now, Keep: keepText(request.Keep), KeepWaited: limitText(r.waitedIdle)}
	r.viewMu.Unlock()

	reusable := request.Binary != "" && request.Binary == r.binary
	if reusable {
		ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
		reusable = r.parker.Park(ctx) == nil
		cancel()
	}

	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if !reusable || r.view.Op != opStarting {
		r.beginReleaseLocked(endedStopped)
		writeJSON(w, http.StatusPreconditionFailed, refused)
		return
	}
	ready := r.view
	ready.Op, ready.Since = opReady, time.Now().Round(0)
	ready.Acted = ready.Since
	device, idle := ready.Device, idleLimit(request.Keep)
	saved := trailEnabled(request.Trail)
	if writeOwner(r.ownerRecord, ready) != nil ||
		writeRecord(request.ID, record{Device: device, Token: request.Token, Version: version.Version, Idle: idle, KeepWaited: r.waitedIdle, Trail: request.Trail.Phone && saved}) != nil {
		r.beginReleaseLocked(endedStopped)
		writeJSON(w, http.StatusInternalServerError, refused)
		return
	}
	if saved {
		r.trail = startTrail(device, request.Owner, request.Trail)
	}
	r.executor = protocol.Executor{Backend: r.parker, Observe: r.trail != nil}
	r.view, r.token, r.idle = ready, request.Token, idle
	r.queue, r.recording = queueWatch{}, time.Time{}
	r.ended = func(how, problem string) {
		writeEnded(request.ID, device, how, problem, idle, r.waitedIdle)
	}
	writeJSON(w, http.StatusOK, struct{}{})
}
