package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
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
func resolveTarget(ctx context.Context, target string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, discoverTimeout)
	defer cancel()
	switch target {
	case "ios":
		devices, err := listSimulators(ctx)
		if err != nil {
			return "", err
		}
		return pickDevice(devices, "booted iOS simulator")
	case "android":
		devices, err := listAndroid(ctx)
		if err != nil {
			return "", err
		}
		return pickAndroid(devices, func(serial string) string { return readSerialNumber(ctx, serial) })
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

// checkPresent explains a device that can't be used now. An error that is not an *Error means the
// devices could not be listed.
func checkPresent(ctx context.Context, device string) error {
	ctx, cancel := context.WithTimeout(ctx, discoverTimeout)
	defer cancel()
	if serial, ok := strings.CutPrefix(device, "android:"); ok {
		devices, err := listAndroid(ctx)
		if err != nil {
			return err
		}
		return checkAndroid(devices, serial)
	}
	devices, err := listSimulators(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(devices, func(d found) bool { return strings.EqualFold(d.device, device) }) {
		return &Error{Code: "no_device", Message: fmt.Sprintf("%s is not a booted iOS simulator. Boot it first.", device)}
	}
	return nil
}

func listSimulators(ctx context.Context) ([]found, error) {
	output, err := exec.CommandContext(ctx, "xcrun", "simctl", "list", "devices", "booted", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("list booted simulators: %w", err)
	}
	return parseSimulators(output)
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

// wireless reports a connection over the network: an mDNS name or an ip:port.
func (d adbDevice) wireless() bool {
	return strings.Contains(d.serial, ":") || strings.Contains(d.serial, "._adb")
}

// loopbackEmulator is the emulator serial that a loopback ip:port, from `adb connect 127.0.0.1:5555`, reaches.
func (d adbDevice) loopbackEmulator() (string, bool) {
	host, port, ok := strings.Cut(d.serial, ":")
	if !ok || (host != "127.0.0.1" && host != "localhost") {
		return "", false
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		return "", false
	}
	return "emulator-" + strconv.Itoa(number-1), true
}

// mdnsSerialNumber is the hardware serial in an mDNS name such as adb-41281JEHN05920-mKCWg6._adb-tls-connect._tcp.
func mdnsSerialNumber(serial string) (string, bool) {
	name, _, ok := strings.Cut(serial, "._adb")
	if !ok {
		return "", false
	}
	name, ok = strings.CutPrefix(name, "adb-")
	if !ok {
		return "", false
	}
	index := strings.LastIndex(name, "-")
	if index <= 0 {
		return "", false
	}
	return name[:index], true
}

// readSerialNumber asks a device for its hardware serial, or returns "" if it can't be read.
func readSerialNumber(ctx context.Context, serial string) string {
	for _, property := range []string{"ro.serialno", "ro.boot.serialno"} {
		output, err := exec.CommandContext(ctx, "adb", "-s", serial, "shell", "getprop", property).Output()
		if value := strings.TrimSpace(string(output)); err == nil && value != "" {
			return value
		}
	}
	return ""
}

// connection ranks how a phone is reached, best first, for listing a phone seen more than once.
func (d adbDevice) connection() int {
	switch {
	case !d.wireless():
		return 0
	case strings.Contains(d.serial, "._adb"):
		return 1
	}
	return 2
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
		if d.wireless() {
			return &Error{Code: "device_offline", Message: fmt.Sprintf("%s is connected over Wi-Fi but offline: unlock the phone and check Wireless debugging is still on, then try again. If it stays offline, turn Wireless debugging off and on.", name)}
		}
		return &Error{Code: "device_offline", Message: fmt.Sprintf("%s is connected but offline: unlock the phone, unplug the cable and plug it in again. If it stays offline, turn USB debugging off and on.", name)}
	}
	return &Error{Code: "device_unavailable", Message: fmt.Sprintf("adb lists %s as %q, so it can't be used. It has to be booted normally with USB debugging on.", name, d.state)}
}

// pickAndroid chooses among the running emulators and the phones connected by USB or Wi-Fi.
// A phone seen more than once is listed once, by USB first, then by its mDNS name. serialNumber
// reads a device's hardware serial; it is called only for an ip:port beside another phone.
func pickAndroid(devices []adbDevice, serialNumber func(serial string) string) (string, error) {
	serials := map[string]bool{}
	for _, device := range devices {
		serials[device.serial] = true
	}
	var ready []adbDevice
	var problems []*Error
	for _, device := range devices {
		if emulator, ok := device.loopbackEmulator(); ok && serials[emulator] {
			continue
		}
		if problem := device.problem(); problem == nil {
			ready = append(ready, device)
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
	return pickDevice(samePhoneOnce(ready, serialNumber), "connected Android emulator or phone")
}

// samePhoneOnce keeps one connection per phone, in the order adb listed them.
func samePhoneOnce(devices []adbDevice, serialNumber func(serial string) string) []found {
	phones := 0
	for _, device := range devices {
		if !device.emulator() {
			phones++
		}
	}
	keys := make([]string, len(devices))
	best := map[string]int{}
	for index, device := range devices {
		key := device.serial
		if number, ok := mdnsSerialNumber(device.serial); ok {
			key = number
		} else if device.wireless() && phones > 1 {
			if number := serialNumber(device.serial); number != "" {
				key = number
			}
		}
		keys[index] = key
		if chosen, ok := best[key]; !ok || device.connection() < devices[chosen].connection() {
			best[key] = index
		}
	}
	var listed []found
	for index, device := range devices {
		if best[keys[index]] != index {
			continue
		}
		name := device.model
		if device.wireless() && !device.emulator() {
			name = strings.TrimSpace(name + " (Wi-Fi)")
		}
		listed = append(listed, found{"android:" + device.serial, name})
	}
	return listed
}

// checkAndroid explains a named device that isn't ready, before a session is started for it.
func checkAndroid(devices []adbDevice, serial string) error {
	for _, device := range devices {
		if device.serial == serial {
			if problem := device.problem(); problem != nil {
				return problem
			}
			return nil
		}
	}
	if strings.HasPrefix(serial, "emulator-") {
		return &Error{Code: "no_device", Message: fmt.Sprintf("adb doesn't see %s. Start the emulator first.", serial)}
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
