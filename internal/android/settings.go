package android

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/settings"
)

// settingValues are Android's words for the values of protocol.SettingValues.
var settingValues = map[string]map[string]string{
	protocol.Appearance: {"light": "no", "dark": "yes"},
	protocol.TextSize:   {"small": "0.85", "normal": "1.0", "large": "1.3", "accessibility": "2.0"},
}

// unsetValue is what settings prints for a setting that has no value of its own.
const unsetValue = "null"

var (
	// nightMode is yes, no, auto or the name of a schedule.
	nightMode = regexp.MustCompile(`(?m)^Night mode: ([a-z_]+)\s*$`)
	fontScale = regexp.MustCompile(`^(` + unsetValue + `|[0-9]+(\.[0-9]+)?)$`)
)

func (a *androidBackend) keeper() *settings.Keeper {
	keeper := &settings.Keeper{Path: a.lock.Name() + ".settings", Read: a.readSetting, Write: a.writeSetting}
	if !a.phone {
		// Another emulator can run on this port later.
		keeper.Identity = func(ctx context.Context) (string, error) {
			name, err := a.run(ctx, "shell", "getprop", "ro.boot.qemu.avd_name")
			if err != nil {
				return "", fmt.Errorf("read the emulator's name: %w", err)
			}
			return strings.TrimSpace(string(name)), nil
		}
	}
	return keeper
}

func (a *androidBackend) set(ctx context.Context, name, value string) error {
	native, known := settingValues[name][value]
	if !known {
		return fmt.Errorf("%w: Android has no %s %q", protocol.ErrNotSent, name, value)
	}
	return a.keeper().Set(ctx, name, native)
}

// restoreSettings doesn't ask whether a phone is locked: it only puts back what was there, and a
// session that expired has usually left the phone's screen off.
func (a *androidBackend) restoreSettings() error {
	ctx, cancel := context.WithTimeout(context.Background(), settings.RestoreTimeout)
	defer cancel()
	return a.keeper().Restore(ctx)
}

// RestoreProblem says why settings that an earlier session changed are still changed, if they are.
func (a *androidBackend) RestoreProblem() error { return a.restoreProblem }

func (a *androidBackend) readSetting(ctx context.Context, name string) (string, error) {
	if name == protocol.Appearance {
		output, err := a.run(ctx, "shell", "cmd", "uimode", "night")
		if err != nil {
			return "", err
		}
		match := nightMode.FindSubmatch(output)
		if match == nil || string(match[1]) == "unknown" {
			return "", fmt.Errorf("Android did not say whether dark theme is on")
		}
		return string(match[1]), nil
	}
	output, err := a.run(ctx, "shell", "settings", "get", "system", "font_scale")
	if err != nil {
		return "", err
	}
	scale := strings.TrimSpace(string(output))
	if !fontScale.MatchString(scale) {
		return "", fmt.Errorf("Android did not say what the font size is")
	}
	return scale, nil
}

func (a *androidBackend) writeSetting(ctx context.Context, name, value string) error {
	args := []string{"shell", "settings", "put", "system", "font_scale", value}
	switch {
	case name == protocol.Appearance:
		args = []string{"shell", "cmd", "uimode", "night", value}
	case value == unsetValue:
		args = []string{"shell", "settings", "delete", "system", "font_scale"}
	}
	_, err := a.run(ctx, args...)
	return err
}
