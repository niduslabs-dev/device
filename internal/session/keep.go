package session

import (
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	// defaultIdle is how long a session may go without a call before it ends, and maxKeep the
	// longest that --keep can make it.
	defaultIdle = 10 * time.Minute
	maxKeep     = time.Hour
)

// ParseKeep reads the value of --keep: how long the session may go without a call.
func ParseKeep(value string) (time.Duration, error) {
	keep, err := time.ParseDuration(value)
	if err != nil {
		return 0, errKeep()
	}
	return keep, checkKeep(keep)
}

func checkKeep(keep time.Duration) error {
	if keep <= defaultIdle || keep > maxKeep {
		return errKeep()
	}
	return nil
}

func errKeep() error {
	return &Error{Code: "usage", Message: fmt.Sprintf("--keep takes a duration over %s and up to %s, such as 30m. Without --keep, a session ends after %s with no calls. While someone waits for the device, every session ends after %s with no calls.",
		limitText(defaultIdle), limitText(maxKeep), limitText(defaultIdle), limitText(defaultWaitedIdle))}
}

// idleTimeout is how long a session without --keep may go without a call.
func idleTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("NIDUS_DEVICE_TEST_IDLE")); err == nil && d > 0 {
		return d
	}
	return defaultIdle
}

// idleLimit is the limit of a session that was started with keep, or without it if keep is 0.
func idleLimit(keep time.Duration) time.Duration {
	if keep > 0 {
		return keep
	}
	return idleTimeout()
}

// keepText is a session's --keep as status shows it, or empty without one.
func keepText(keep time.Duration) string {
	if keep <= 0 {
		return ""
	}
	return limitText(keep)
}

// limitText writes a limit exactly and without zero units: 30m, not 30m0s.
func limitText(limit time.Duration) string {
	text := limit.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
