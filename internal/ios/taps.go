package ios

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	// liftMargin is how long before the next tap a finger is lifted. The simulator skips the time when
	// no finger is down, so a press fills its gap. One that ends just as the next starts scrambles their order.
	liftMargin = 10 * time.Millisecond
	// touchLogLimit is how long reading the touches from the simulator's log may take.
	touchLogLimit = 3 * time.Second
	// touchLogClose is how long a child of the command may keep its output open after it ended.
	touchLogClose = time.Second
	touchLogForm  = "2006-01-02 15:04:05.000000-0700"
	// touchPredicate picks the line that the simulator's backboardd logs each time a finger goes down.
	touchPredicate = `process == "backboardd" AND eventMessage CONTAINS "presence: touching"`
)

// touch is one tap as the runner takes it. Times are in seconds, and At counts from the first tap.
type touch struct {
	X    int     `json:"x"`
	Y    int     `json:"y"`
	At   float64 `json:"at"`
	Hold float64 `json:"hold"`
}

// touches plans a run of taps. Touches land on whole frames, so a gap that isn't one would come out
// shorter for some of them, and it is rounded up. The gap after a held tap is one the simulator skips, so the next tap
// follows at once.
func touches(taps []protocol.TapPoint, gap time.Duration) []touch {
	gap = protocol.FrameGap(gap)
	var planned []touch
	var at time.Duration
	for _, tap := range taps {
		press := gap - liftMargin
		next := gap
		if tap.Hold > 0 {
			press, next = tap.Hold, tap.Hold+gap
		}
		planned = append(planned, touch{X: tap.X, Y: tap.Y, At: at.Seconds(), Hold: press.Seconds()})
		at += next
	}
	return planned
}

// touchTimes starts reading when the last taps went down, so that the screen can be read meanwhile. The
// function it returns waits for the answer, which is nil unless the log has exactly count touches
// since started.
func (b *iosBackend) touchTimes(started time.Time, count int) func() []time.Duration {
	if count < 2 {
		return nil
	}
	result := make(chan []time.Duration, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), touchLogLimit)
		defer cancel()
		last := strconv.Itoa(int((time.Since(started) + touchLogLimit).Seconds())) + "s"
		command := b.simctl(ctx, "spawn", b.device, "log", "show", "--last", last, "--style", "ndjson",
			"--predicate", touchPredicate)
		command.WaitDelay = touchLogClose
		output, err := command.Output()
		if err != nil {
			result <- nil
			return
		}
		times := parseTouchTimes(string(output), started)
		if len(times) != count {
			times = nil
		}
		result <- times
	}()
	return func() []time.Duration { return <-result }
}

// parseTouchTimes reads the time of each logged touch since started, one JSON object on a line.
func parseTouchTimes(output string, started time.Time) []time.Duration {
	var times []time.Duration
	for line := range strings.Lines(output) {
		var entry struct {
			Timestamp    string `json:"timestamp"`
			EventMessage string `json:"eventMessage"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.EventMessage == "" {
			continue
		}
		at, err := time.Parse(touchLogForm, entry.Timestamp)
		if err != nil {
			return nil
		}
		if since := at.Sub(started); since >= 0 {
			times = append(times, since)
		}
	}
	return times
}
