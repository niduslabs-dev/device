package session

import (
	"errors"
	"regexp"
	"strings"
)

var (
	iosUDID       = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	androidSerial = regexp.MustCompile(`^[a-zA-Z0-9\[][a-zA-Z0-9_.:\[\]-]{0,127}$`)
)

func normalizeDevice(device string) (string, error) {
	platform, id, _ := strings.Cut(device, ":")
	switch strings.ToLower(platform) {
	case "ios":
		if iosUDID.MatchString(id) {
			return "ios:" + strings.ToUpper(id), nil
		}
	case "android":
		if androidSerial.MatchString(id) {
			// ADB serials are case-sensitive.
			return "android:" + id, nil
		}
	}
	return "", errors.New("device must be ios:UDID or android:serial")
}
