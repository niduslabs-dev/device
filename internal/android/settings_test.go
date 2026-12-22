package android

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/settings"
)

// settingsScript is an Android that keeps its night mode and font scale in files.
const settingsScript = `
[ -f "$d/broken" ] && exit 1
case "$4 $5" in
"getprop ro.boot.qemu.avd_name") echo Pixel_9 ;;
"cmd uimode")
  [ -n "$7" ] && echo "$7" > "$d/night"
  read -r night < "$d/night"
  echo "Night mode: $night" ;;
"settings get") read -r font < "$d/font"; echo "$font" ;;
"settings put") echo "$8" > "$d/font" ;;
"settings delete") echo null > "$d/font"; echo "Deleted 1 rows" ;;
esac`

func writeState(t *testing.T, directory, night, font string) {
	t.Helper()
	for name, value := range map[string]string{"night": night, "font": font} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func assertState(t *testing.T, directory, night, font string) {
	t.Helper()
	for name, want := range map[string]string{"night": night, "font": font} {
		if data, err := os.ReadFile(filepath.Join(directory, name)); err != nil || strings.TrimSpace(string(data)) != want {
			t.Fatalf("%s is %q, want %q (%v)", name, data, want, err)
		}
	}
}

func setBoth(t *testing.T, a *androidBackend) {
	t.Helper()
	for name, value := range map[string]string{protocol.Appearance: "dark", protocol.TextSize: "accessibility"} {
		if _, err := a.Call(context.Background(), protocol.Command{Op: "set", Setting: name, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSettingsArePutBackExactly(t *testing.T) {
	for _, original := range []struct{ night, font string }{{"no", "1.0"}, {"auto", "null"}, {"custom_schedule", "1.15"}} {
		a, _ := openFakeEmulator(t, settingsScript)
		directory := os.Getenv("PATH")
		writeState(t, directory, original.night, original.font)
		setBoth(t, a)
		assertState(t, directory, "yes", "2.0")
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		assertState(t, directory, original.night, original.font)
	}
}

func TestTheNextSessionPutsBackWhatAKilledOneChanged(t *testing.T) {
	a, _ := openFakeEmulator(t, settingsScript)
	directory := os.Getenv("PATH")
	writeState(t, directory, "auto", "null")
	setBoth(t, a)
	next, err := New("emulator-5554", a.lock)
	if err != nil {
		t.Fatal(err)
	}
	assertState(t, directory, "auto", "null")
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsThatCannotBePutBackAreReportedAndRetried(t *testing.T) {
	a, _ := openFakeEmulator(t, settingsScript)
	directory := os.Getenv("PATH")
	writeState(t, directory, "auto", "null")
	setBoth(t, a)
	broken := filepath.Join(directory, "broken")
	if err := os.WriteFile(broken, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var unrestored *settings.RestoreError
	if err := a.Close(); !errors.As(err, &unrestored) {
		t.Fatalf("close: %v", err)
	}
	os.Remove(broken)
	next, err := New("emulator-5554", a.lock)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if problem := next.(*androidBackend).RestoreProblem(); problem != nil {
		t.Fatal(problem)
	}
	assertState(t, directory, "auto", "null")
}

func TestSettingsOfALockedPhone(t *testing.T) {
	directory := t.TempDir()
	// The helper says the phone is locked once the file named locked is there.
	script := `#!/bin/sh
d="` + directory + `"
[ "$1" = start-server ] && exit 0
if [ "$3 $4" = "shell -T" ]; then
  echo "ready 1"
  while read id op rest; do
    if [ -f "$d/locked" ]; then printf 'unsent %s 6\nlocked' "$id"; else printf 'ok %s 0\n' "$id"; fi
  done
  exit 0
fi
[ "$5" = ro.build.version.sdk ] && { echo 36; exit 0; }
` + settingsScript + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	writeState(t, directory, "auto", "1.0")
	a := openFakePhone(t)
	setBoth(t, a)
	if err := os.WriteFile(filepath.Join(directory, "locked"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Call(context.Background(), protocol.Command{Op: "set", Setting: protocol.Appearance, Value: "light"}); !errors.Is(err, protocol.ErrNotSent) {
		t.Fatalf("set on a locked phone: %v", err)
	}
	assertState(t, directory, "yes", "2.0")
	// Putting settings back doesn't wait for someone to unlock the phone.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	assertState(t, directory, "auto", "1.0")
}

func TestEverySettingValueHasAnAndroidOne(t *testing.T) {
	for name, values := range protocol.SettingValues {
		for _, value := range values {
			if settingValues[name][value] == "" {
				t.Errorf("no %s %s", name, value)
			}
		}
	}
}
