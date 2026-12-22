package ios

import (
	"context"
	"fmt"
	"strings"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/settings"
)

// settingValues are simctl's words for the values of protocol.SettingValues, and settingOptions its
// words for the settings.
var (
	settingValues = map[string]map[string]string{
		protocol.Appearance: {"light": "light", "dark": "dark"},
		protocol.TextSize: {
			"small": "small", "normal": "large", "large": "extra-extra-extra-large", "accessibility": "accessibility-large",
		},
	}
	settingOptions = map[string]string{protocol.Appearance: "appearance", protocol.TextSize: "content_size"}
)

func (b *iosBackend) keeper() *settings.Keeper {
	return &settings.Keeper{Path: b.lock.Name() + ".settings", Read: b.readSetting, Write: b.writeSetting}
}

func (b *iosBackend) set(ctx context.Context, name, value string) error {
	native, known := settingValues[name][value]
	if !known {
		return fmt.Errorf("%w: iOS has no %s %q", protocol.ErrNotSent, name, value)
	}
	return b.keeper().Set(ctx, name, native)
}

func (b *iosBackend) restoreSettings(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, settings.RestoreTimeout)
	defer cancel()
	return b.keeper().Restore(ctx)
}

// RestoreProblem says why settings that an earlier session changed are still changed, if they are.
func (b *iosBackend) RestoreProblem() error { return b.restoreProblem }

func (b *iosBackend) readSetting(ctx context.Context, name string) (string, error) {
	output, err := b.simctl(ctx, "ui", b.device, settingOptions[name]).Output()
	if err != nil {
		return "", fmt.Errorf("read the simulator's %s: %w", name, err)
	}
	value := strings.TrimSpace(string(output))
	if value == "" || value == "unknown" || value == "unsupported" {
		return "", fmt.Errorf("the simulator's %s is %q", name, value)
	}
	return value, nil
}

func (b *iosBackend) writeSetting(ctx context.Context, name, value string) error {
	if output, err := b.simctl(ctx, "ui", b.device, settingOptions[name], value).CombinedOutput(); err != nil {
		return fmt.Errorf("change the simulator's %s: %w: %s", name, err, strings.TrimSpace(string(output)))
	}
	return nil
}
