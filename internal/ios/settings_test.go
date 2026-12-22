package ios

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

// settingsScript is a simulator that keeps its appearance and content size in files.
const settingsScript = `
if [ "$2" = ui ]; then
  [ -f "$d/broken" ] && exit 1
  [ -n "$5" ] && { echo "$5" > "$d/$4"; exit 0; }
  read -r value < "$d/$4"; echo "$value"
fi
exit 0`

func fakeSettings(t *testing.T) (*iosBackend, func(appearance, size string)) {
	t.Helper()
	backend, _ := fakeRunner(t)
	fakeSimctl(t, settingsScript)
	directory := os.Getenv("PATH")
	for name, value := range map[string]string{"appearance": "light", "content_size": "extra-large"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := os.Create(filepath.Join(t.TempDir(), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	backend.device, backend.lock, backend.reservation = "SIM", lock, lock.Name()+".ios"
	for name, value := range map[string]string{protocol.Appearance: "dark", protocol.TextSize: "accessibility"} {
		if _, err := backend.Call(context.Background(), protocol.Command{Op: "set", Setting: name, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(appearance, size string) {
		t.Helper()
		for name, want := range map[string]string{"appearance": appearance, "content_size": size} {
			if data, err := os.ReadFile(filepath.Join(directory, name)); err != nil || strings.TrimSpace(string(data)) != want {
				t.Fatalf("%s is %q, want %q (%v)", name, data, want, err)
			}
		}
	}
	assert("dark", "accessibility-large")
	return backend, assert
}

func TestAParkedSessionHasItsSettingsPutBack(t *testing.T) {
	backend, assert := fakeSettings(t)
	if err := backend.Park(context.Background()); err != nil {
		t.Fatal(err)
	}
	assert("light", "extra-large")
}

func TestASessionThatCannotRestoreIsNotParked(t *testing.T) {
	backend, assert := fakeSettings(t)
	broken := filepath.Join(os.Getenv("PATH"), "broken")
	if err := os.WriteFile(broken, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := backend.Park(context.Background()); err == nil || !strings.Contains(err.Error(), "could not be put back") {
		t.Fatalf("park: %v", err)
	}
	os.Remove(broken)
	if err := backend.restoreSettings(context.Background()); err != nil {
		t.Fatal(err)
	}
	assert("light", "extra-large")
}

func TestTheNextStartPutsBackWhatAKilledSessionChanged(t *testing.T) {
	backend, assert := fakeSettings(t)
	// With no xcodebuild and an empty cache the runner can't start, which is after the restore.
	t.Setenv("HOME", t.TempDir())
	if _, err := New("SIM", backend.lock); err == nil {
		t.Fatal("a runner started")
	}
	assert("light", "extra-large")
}

func TestEverySettingValueHasASimulatorOne(t *testing.T) {
	for name, values := range protocol.SettingValues {
		for _, value := range values {
			if settingValues[name][value] == "" {
				t.Errorf("no %s %s", name, value)
			}
		}
	}
}
