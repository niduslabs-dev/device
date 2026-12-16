package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	iosUDID       = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	androidSerial = regexp.MustCompile(`^[a-zA-Z0-9\[][a-zA-Z0-9_.:\[\]-]{0,127}$`)
)

const discoverTimeout = 15 * time.Second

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
	return "", &Error{Code: "usage", Message: "Name the device as ios, android, ios:<udid> or android:<serial>."}
}

// found is a running device that `use ios` or `use android` can pick.
type found struct {
	device string
	name   string
}

// resolveTarget turns ios or android into the one running device of that kind.
func resolveTarget(target string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), discoverTimeout)
	defer cancel()
	switch target {
	case "ios":
		output, err := exec.CommandContext(ctx, "xcrun", "simctl", "list", "devices", "booted", "--json").Output()
		if err != nil {
			return "", fmt.Errorf("list booted simulators: %w", err)
		}
		devices, err := parseSimulators(output)
		if err != nil {
			return "", err
		}
		return pickDevice(devices, "booted iOS simulator")
	case "android":
		output, err := exec.CommandContext(ctx, "adb", "devices").Output()
		if err != nil {
			return "", fmt.Errorf("list Android emulators (is adb on PATH?): %w", err)
		}
		return pickDevice(parseEmulators(string(output)), "connected Android emulator")
	}
	return normalizeDevice(target)
}

func parseSimulators(data []byte) ([]found, error) {
	var list struct {
		Devices map[string][]struct {
			UDID  string `json:"udid"`
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, errors.New("simctl returned an unreadable device list")
	}
	var devices []found
	for runtime, simulators := range list.Devices {
		if !strings.Contains(runtime, ".iOS-") {
			continue
		}
		for _, simulator := range simulators {
			if simulator.State == "Booted" {
				devices = append(devices, found{"ios:" + simulator.UDID, simulator.Name})
			}
		}
	}
	slices.SortFunc(devices, func(a, b found) int { return strings.Compare(a.device, b.device) })
	return devices, nil
}

func parseEmulators(output string) []found {
	var devices []found
	for line := range strings.Lines(output) {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasPrefix(fields[0], "emulator-") && fields[1] == "device" {
			devices = append(devices, found{device: "android:" + fields[0]})
		}
	}
	return devices
}

func pickDevice(devices []found, kind string) (string, error) {
	switch len(devices) {
	case 0:
		return "", &Error{Code: "no_device", Message: fmt.Sprintf("There is no %s. Start one first.", kind)}
	case 1:
		return devices[0].device, nil
	}
	lines := []string{fmt.Sprintf("There is more than one %s. Pick one:", kind)}
	for _, device := range devices {
		line := "  device use " + device.device + " --as <name>"
		if device.name != "" {
			line += "  # " + device.name
		}
		lines = append(lines, line)
	}
	return "", &Error{Code: "several_devices", Message: strings.Join(lines, "\n")}
}
