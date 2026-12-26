package session

import (
	"fmt"
	"os"
	"time"
)

// While someone waits for the device with `use --wait`, a session on it ends sooner than its own
// limit, so that a long --keep doesn't hold up the queue.
const (
	// defaultWaitedIdle is how long a session may go without a call while someone waits.
	defaultWaitedIdle = 2 * time.Minute
	// graceShare makes the grace a quarter of that, 30 s: the least time between the arrival of a
	// waiter and the end of a session that was idle already.
	graceShare = 4
	// recordingActivity is how long a running recording counts as activity. Only some Android
	// devices limit a recording themselves, and a forgotten one must not hold up the queue.
	recordingActivity = 3 * time.Minute
	// missedLooks is a gap between two looks at the queue that means this process didn't run,
	// mostly because the computer was asleep.
	missedLooks = 10 * time.Second
)

func waitedIdle() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("NIDUS_DEVICE_TEST_WAITED_IDLE")); err == nil && d > 0 {
		return d
	}
	return defaultWaitedIdle
}

// queueWatch is what a runner knows about the waiters while its session is idle.
type queueWatch struct {
	// since is when the runner first saw someone wait, without a break, or zero.
	since  time.Time
	looked time.Time
}

// look notes whether someone waits now, and reports whether someone has for all of grace. Times are
// wall clock times, because the monotonic clock stops while the computer sleeps. The grace starts
// again after such a gap: the holder slept too.
func (q *queueWatch) look(now time.Time, waited bool, grace time.Duration) bool {
	gap := now.Sub(q.looked)
	q.looked = now
	if !waited {
		q.since = time.Time{}
		return false
	}
	if q.since.IsZero() || gap < 0 || gap > missedLooks {
		q.since = now
	}
	return now.Sub(q.since) >= grace
}

// lastActive is the end of the last call, or later while a recording runs. The caller holds viewMu.
func (r *runner) lastActive(now time.Time) time.Time {
	active := r.view.Acted
	if r.recording.IsZero() {
		return active
	}
	recorded := r.recording.Add(recordingActivity)
	if recorded.After(now) {
		recorded = now
	}
	if recorded.After(active) {
		return recorded
	}
	return active
}

// inactiveFor reports whether nothing has happened for limit. The caller holds viewMu.
func (r *runner) inactiveFor(now time.Time, limit time.Duration) bool {
	return r.view.Op == opReady && !r.view.Busy && now.Sub(r.lastActive(now)) >= limit
}

// noteRecording follows whether a recording runs.
func (r *runner) noteRecording(op string, failed bool) {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	switch {
	case op == "record-start" && !failed:
		r.recording = time.Now().Round(0)
	case op == "record-stop":
		r.recording = time.Time{}
	}
}

// yieldToQueue ends an idle session that someone waits for. The queue is looked at only once the
// session could end within the grace, and without viewMu, so no call or status waits for the disk.
func (r *runner) yieldToQueue() {
	if r.waitedIdle <= 0 {
		return
	}
	grace := r.waitedIdle / graceShare
	r.viewMu.Lock()
	near := r.inactiveFor(time.Now().Round(0), r.waitedIdle-grace)
	r.viewMu.Unlock()
	if !near {
		return
	}
	queue, err := liveTickets(r.lockpath)

	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	now := time.Now().Round(0)
	// A call that came in the meantime is seen here, and one that comes later is refused.
	if r.queue.look(now, err == nil && len(queue) > 0, grace) && r.inactiveFor(now, r.waitedIdle) {
		r.beginReleaseLocked(endedFreed)
	}
}

// WaitingNotice tells a session's holder that others wait for the device, or is empty.
func WaitingNotice(id string) string {
	current, err := readRecord(id)
	// An older runner doesn't look at the queue, so it says nothing about it.
	if err != nil || current.Ended != "" || current.KeepWaited <= 0 {
		return ""
	}
	_, lockpath, err := paths(current.Device)
	if err != nil {
		return ""
	}
	queue, err := liveTickets(lockpath)
	if err != nil || len(queue) == 0 {
		return ""
	}
	return fmt.Sprintf("%d waiting for this device. With no call for %s it goes to them.", len(queue), limitText(current.KeepWaited))
}
