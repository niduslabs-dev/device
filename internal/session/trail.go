package session

import (
	"context"
	"errors"
	"fmt"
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

// TrailDir is the folder with the saved sessions.
func TrailDir() (string, error) {
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	return trail.Dir(dir), nil
}

// SwitchTrail turns the trail on or off, for every device or for one phone, named as in use. It
// returns the phone's name as device knows it.
func SwitchTrail(phone string, on bool) (string, error) {
	dir, err := TrailDir()
	if err != nil {
		return "", err
	}
	if phone == "" {
		return "", trail.Switch(dir, "", on)
	}
	platform, serial, _ := strings.Cut(phone, ":")
	if strings.EqualFold(platform, "ios") || strings.EqualFold(platform, "android") && (adbDevice{serial: serial}).emulator() {
		return "", &Error{Code: "usage", Message: phone + " can't be turned on or off by itself. Simulators and emulators follow device trail on and device trail off."}
	}
	if !strings.EqualFold(platform, "android") || !androidSerial.MatchString(serial) {
		return "", &Error{Code: "usage", Message: "Name the phone as android:<serial>."}
	}
	number, err := phoneSerialNumber(serial)
	if err != nil {
		return "", err
	}
	return "android:" + serial, trail.Switch(dir, number, on)
}

// phoneSerialNumber is a connected phone's hardware serial number. It is never empty without an
// error, because the trail's settings take an empty one for every device.
func phoneSerialNumber(serial string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), serialTimeout)
	defer cancel()
	if number := readSerialNumber(ctx, serial); number != "" {
		return number, nil
	}
	const unchanged = " The trail was not changed."
	if err := checkPresent(context.Background(), "android:"+serial); err != nil {
		var known *Error
		if errors.As(err, &known) {
			return "", &Error{Code: known.Code, Message: known.Message + unchanged}
		}
		return "", err
	}
	return "", &Error{Code: "no_serial", Message: fmt.Sprintf("The hardware serial number of android:%s couldn't be read.%s", serial, unchanged)}
}
