package session

import (
	"context"
	"os"
	"strings"
	"time"

	"niduslabs.dev/device/internal/trail"
	"niduslabs.dev/device/internal/version"
)

// serialTimeout is the longest that use waits for a phone's hardware serial number.
const serialTimeout = 3 * time.Second

// trailTarget is a device as the trail's settings know it. A phone is asked for its serial number
// only if the trail is on for some phone.
func trailTarget(ctx context.Context, dir, device string) trail.Target {
	serial, android := strings.CutPrefix(device, "android:")
	if !android || (adbDevice{serial: serial}).emulator() {
		return trail.Target{}
	}
	target := trail.Target{Phone: true}
	if trail.AnyPhone(dir) {
		ctx, cancel := context.WithTimeout(ctx, serialTimeout)
		defer cancel()
		target.Serial = readSerialNumber(ctx, serial)
	}
	return target
}

func trailEnabled(target trail.Target) bool {
	dir, err := stateDir()
	return err == nil && trail.Enabled(trail.Dir(dir), target)
}

// startTrail begins the trail of the session that this runner process now has. Its standard error
// is the runner's log.
func startTrail(device, owner string, target trail.Target) *trail.Writer {
	dir, err := stateDir()
	if err != nil {
		return nil
	}
	return trail.Start(trail.Dir(dir), trail.Session{Device: device, Owner: owner, Version: version.Version}, target, os.Stderr)
}

// TrailNotice is what the person has to know about a new session on a phone whose trail is on, or empty.
func TrailNotice(id string) string {
	current, err := readRecord(id)
	if err != nil || !current.Trail {
		return ""
	}
	return "The trail is on for this phone, so this session's steps are saved on this computer. To turn it off: device trail off " + current.Device
}
