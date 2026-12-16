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
		devices, err := listAndroid(ctx)
		if err != nil {
			return "", err
		}
		return pickAndroid(devices)
	}
	device, err := normalizeDevice(target)
	if err != nil {
		return "", err
	}
	if serial, ok := strings.CutPrefix(device, "android:"); ok && !strings.HasPrefix(serial, "emulator-") {
		devices, err := listAndroid(ctx)
		if err != nil {
			return "", err
		}
		if err := checkAndroid(devices, serial); err != nil {
			return "", err
		}
	}
	return device, nil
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

// adbDevice is one line of `adb devices -l`.
type adbDevice struct {
	serial string
	state  string
	model  string
}

func listAndroid(ctx context.Context) ([]adbDevice, error) {
	output, err := exec.CommandContext(ctx, "adb", "devices", "-l").Output()
	if err != nil {
		return nil, fmt.Errorf("list Android devices (is adb on PATH?): %w", err)
	}
	return parseADBDevices(string(output)), nil
}

func parseADBDevices(output string) []adbDevice {
	var devices []adbDevice
	for line := range strings.Lines(output) {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		device := adbDevice{serial: fields[0], state: fields[1]}
		if device.state == "no" && len(fields) > 2 && strings.HasPrefix(fields[2], "permissions") {
			device.state = "no permissions"
		}
		for _, field := range fields[2:] {
			if model, ok := strings.CutPrefix(field, "model:"); ok {
				device.model = strings.ReplaceAll(model, "_", " ")
			}
		}
		devices = append(devices, device)
	}
	return devices
}

func (d adbDevice) emulator() bool { return strings.HasPrefix(d.serial, "emulator-") }

// wireless reports a connection over the network, which is only used when named by its serial.
func (d adbDevice) wireless() bool {
	return strings.Contains(d.serial, ":") || strings.Contains(d.serial, "._adb")
}

// problem says why adb can't use the device, or nothing if it can.
func (d adbDevice) problem() *Error {
	name := d.serial
	if d.model != "" {
		name += " (" + d.model + ")"
	}
	switch d.state {
	case "device":
		return nil
	case "unauthorized", "authorizing":
		return &Error{Code: "device_unauthorized", Message: fmt.Sprintf("%s hasn't allowed USB debugging from this Mac: unlock the phone and tap Allow, then try again. If no prompt shows, unplug the cable and plug it in again.", name)}
	case "offline", "connecting":
		return &Error{Code: "device_offline", Message: fmt.Sprintf("%s is connected but offline: unlock the phone, unplug the cable and plug it in again. If it stays offline, turn USB debugging off and on.", name)}
	}
	return &Error{Code: "device_unavailable", Message: fmt.Sprintf("adb lists %s as %q, so it can't be used. It has to be booted normally with USB debugging on.", name, d.state)}
}

// pickAndroid chooses among the running emulators and the phones connected by USB.
func pickAndroid(devices []adbDevice) (string, error) {
	var ready []found
	var problems []*Error
	for _, device := range devices {
		if !device.emulator() && device.wireless() {
			continue
		}
		if problem := device.problem(); problem == nil {
			ready = append(ready, found{"android:" + device.serial, device.model})
		} else if !device.emulator() {
			problems = append(problems, problem)
		}
	}
	if len(ready) == 0 && len(problems) > 0 {
		messages := make([]string, len(problems))
		for index, problem := range problems {
			messages[index] = problem.Message
		}
		return "", &Error{Code: problems[0].Code, Message: strings.Join(messages, "\n")}
	}
	return pickDevice(ready, "connected Android emulator or phone")
}

// checkAndroid explains a named phone that isn't ready, before a session is started for it.
func checkAndroid(devices []adbDevice, serial string) error {
	for _, device := range devices {
		if device.serial == serial {
			if problem := device.problem(); problem != nil {
				return problem
			}
			return nil
		}
	}
	return &Error{Code: "no_device", Message: fmt.Sprintf("adb doesn't see %s. Plug the phone in with a data cable and turn on USB debugging.", serial)}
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
