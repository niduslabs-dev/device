// Package react reads the component tree of a React Native dev build through Metro's debugger.
package react

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

//go:embed tree.js
var treeScript string

const (
	maxComponents = 300
	maxListBytes  = 1 << 20
)

type target struct {
	AppID       string `json:"appId"`
	Description string `json:"description"`
	DeviceName  string `json:"deviceName"`
	Socket      string `json:"webSocketDebuggerUrl"`
	ReactNative struct {
		Device string `json:"logicalDeviceId"`
	} `json:"reactNative"`
}

// Read returns the mounted components of app on the device Metro knows as deviceName.
func Read(ctx context.Context, port int, app, deviceName, filter string) (protocol.Result, error) {
	if app == "" {
		return protocol.Result{}, errors.New("open an app first")
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	targets, err := list(ctx, address)
	if err != nil {
		return protocol.Result{}, fmt.Errorf("no Metro answered on port %d. Start the app's dev server, or name its port with --port.", port)
	}
	chosen, err := pick(targets, app, deviceName)
	if err != nil {
		return protocol.Result{}, err
	}
	argument, _ := json.Marshal(strings.ToLower(filter))
	expression := fmt.Sprintf("%s(%s, %d)", strings.TrimSpace(treeScript), argument, maxComponents)
	value, err := evaluate(ctx, address, chosen.Socket, expression)
	if err != nil {
		return protocol.Result{}, fmt.Errorf("read the React tree: %w", err)
	}
	return decode(value, app, filter)
}

func list(ctx context.Context, address string) ([]target, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	response, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New(response.Status)
	}
	var targets []target
	err = json.NewDecoder(http.MaxBytesReader(nil, response.Body, maxListBytes)).Decode(&targets)
	return targets, err
}

// pick finds the app's page on this device. Android's device names go on after the model, as in
// "sdk_gphone64_arm64 - 16 - API 36".
func pick(targets []target, app, deviceName string) (target, error) {
	var matches []target
	var elsewhere []string
	for _, candidate := range targets {
		if candidate.AppID != app || !strings.HasPrefix(candidate.Description, "React Native") || candidate.Socket == "" {
			continue
		}
		if candidate.DeviceName == deviceName || strings.HasPrefix(candidate.DeviceName, deviceName+" - ") {
			matches = append(matches, candidate)
		} else if !slices.Contains(elsewhere, candidate.DeviceName) {
			elsewhere = append(elsewhere, candidate.DeviceName)
		}
	}
	switch {
	case len(matches) == 0 && len(elsewhere) > 0:
		return target{}, fmt.Errorf("%s is connected to Metro from %s, but not from this device (%s). Open its dev build here.", app, strings.Join(elsewhere, ", "), deviceName)
	case len(matches) == 0:
		return target{}, fmt.Errorf("%s is not connected to Metro. It has to be a dev build, running and loaded from this Metro. A release build never connects.", app)
	}
	last := matches[len(matches)-1]
	for _, match := range matches {
		if match.ReactNative.Device != last.ReactNative.Device {
			return target{}, fmt.Errorf("%s is connected to Metro from more than one device named %s, so it's unclear which to read", app, deviceName)
		}
	}
	return last, nil
}

func decode(value, app, filter string) (protocol.Result, error) {
	var answer struct {
		Error      string               `json:"error"`
		Components []protocol.Component `json:"components"`
		Omitted    int                  `json:"omitted"`
	}
	if err := json.Unmarshal([]byte(value), &answer); err != nil {
		return protocol.Result{}, errors.New("the app's answer about its React tree could not be read")
	}
	switch {
	case answer.Error == "release":
		return protocol.Result{}, fmt.Errorf("%s is a release build. Components can only be read from a dev build.", app)
	case answer.Error == "no-hook":
		return protocol.Result{}, fmt.Errorf("%s has no React DevTools hook. It has to be a dev build with React loaded.", app)
	case len(answer.Components) == 0 && filter != "":
		return protocol.Result{Text: fmt.Sprintf("(no mounted component with %q in its name)", filter)}, nil
	case len(answer.Components) == 0:
		return protocol.Result{Text: "(no mounted React components)"}, nil
	}
	for index := range answer.Components {
		redactComponent(&answer.Components[index])
	}
	return protocol.Result{Components: answer.Components, Omitted: answer.Omitted}, nil
}
