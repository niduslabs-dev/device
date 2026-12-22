package settings

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

// fakeDevice holds settings, and refuses to write the names in broken.
type fakeDevice struct {
	values map[string]string
	broken map[string]bool
	writes int
	// written is called before each write.
	written func()
}

func (d *fakeDevice) keeper(path string) *Keeper {
	return &Keeper{
		Path: path,
		Read: func(_ context.Context, name string) (string, error) {
			value, known := d.values[name]
			if !known {
				return "", errors.New("no such setting")
			}
			return value, nil
		},
		Write: func(_ context.Context, name, value string) error {
			d.writes++
			if d.written != nil {
				d.written()
			}
			if d.broken[name] {
				return errors.New("the device said no")
			}
			d.values[name] = value
			return nil
		},
	}
}

func newDevice() *fakeDevice {
	return &fakeDevice{values: map[string]string{"appearance": "auto", "text-size": "null", "other": "1"}, broken: map[string]bool{}}
}

func TestARunnerThatDiesLeavesTheOriginalsForTheNext(t *testing.T) {
	// A path that would be a pattern to a glob.
	directory := filepath.Join(t.TempDir(), "[a]*")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "device.lock.settings")
	device, ctx := newDevice(), context.Background()
	device.written = func() {
		if saved, err := load(path); err != nil || saved["appearance"] != "auto" {
			t.Fatalf("a setting was changed before its original was saved: %v, %v", saved, err)
		}
	}
	for _, change := range [][2]string{{"appearance", "yes"}, {"appearance", "no"}, {"text-size", "2.0"}} {
		if err := device.keeper(path).Set(ctx, change[0], change[1]); err != nil {
			t.Fatal(err)
		}
	}
	if device.values["appearance"] != "no" || device.values["text-size"] != "2.0" {
		t.Fatalf("set left %v", device.values)
	}
	device.written = nil
	if err := device.keeper(path).Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if want := newDevice().values; !maps.Equal(device.values, want) {
		t.Fatalf("restored %v, want %v", device.values, want)
	}
	if left, _ := os.ReadDir(directory); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	writes := device.writes
	if err := device.keeper(path).Restore(ctx); err != nil || device.writes != writes {
		t.Fatalf("a second restore wrote again: %v", err)
	}
}

func TestOnlyWhatWasChangedIsPutBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings")
	device, ctx := newDevice(), context.Background()
	if err := device.keeper(path).Set(ctx, "appearance", "yes"); err != nil {
		t.Fatal(err)
	}
	device.values["text-size"] = "1.3"
	if err := device.keeper(path).Restore(ctx); err != nil || device.values["text-size"] != "1.3" || device.values["appearance"] != "auto" {
		t.Fatalf("%v, %v", device.values, err)
	}
}

func TestAFailedRestoreIsKeptForARetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings")
	device, ctx := newDevice(), context.Background()
	for name, value := range map[string]string{"appearance": "yes", "text-size": "2.0"} {
		if err := device.keeper(path).Set(ctx, name, value); err != nil {
			t.Fatal(err)
		}
	}
	device.broken["text-size"] = true
	err := device.keeper(path).Restore(ctx)
	var unrestored *RestoreError
	if !errors.As(err, &unrestored) || !strings.Contains(err.Error(), "the text size that a session changed could not be put back") || strings.Contains(err.Error(), "appearance") {
		t.Fatalf("got %v", err)
	}
	if saved, err := load(path); err != nil || len(saved) != 1 || saved["text-size"] != "null" {
		t.Fatalf("saved %v, %v", saved, err)
	}
	// A change in the meantime must not replace the original.
	device.broken = map[string]bool{}
	if err := device.keeper(path).Set(ctx, "text-size", "1.3"); err != nil {
		t.Fatal(err)
	}
	if err := device.keeper(path).Restore(ctx); err != nil || !maps.Equal(device.values, newDevice().values) {
		t.Fatalf("%v, %v", device.values, err)
	}
}

func TestNothingIsChangedThatCouldNotBePutBack(t *testing.T) {
	ctx := context.Background()
	for name, prepare := range map[string]func(t *testing.T, device *fakeDevice, path string) *Keeper{
		"the value can't be read": func(_ *testing.T, device *fakeDevice, path string) *Keeper {
			delete(device.values, "appearance")
			return device.keeper(path)
		},
		"the value can't be saved": func(_ *testing.T, device *fakeDevice, path string) *Keeper {
			return device.keeper(filepath.Join(path, "missing", "settings"))
		},
		"the saved values are unreadable": func(t *testing.T, device *fakeDevice, path string) *Keeper {
			if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			return device.keeper(path)
		},
		"the device can't be told apart": func(_ *testing.T, device *fakeDevice, path string) *Keeper {
			keeper := device.keeper(path)
			keeper.Identity = func(context.Context) (string, error) { return "", errors.New("no name") }
			return keeper
		},
	} {
		t.Run(name, func(t *testing.T) {
			device := newDevice()
			keeper := prepare(t, device, filepath.Join(t.TempDir(), "settings"))
			if err := keeper.Set(ctx, "appearance", "yes"); !errors.Is(err, protocol.ErrNotSent) || device.writes != 0 {
				t.Fatalf("%v after %d writes", err, device.writes)
			}
		})
	}
}

func TestUnreadableSavedValuesAreReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	var unrestored *RestoreError
	if err := newDevice().keeper(path).Restore(context.Background()); !errors.As(err, &unrestored) || !strings.Contains(err.Error(), path) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestAValueTheDeviceIgnoresIsAnError(t *testing.T) {
	device := newDevice()
	keeper := device.keeper(filepath.Join(t.TempDir(), "settings"))
	keeper.Write = func(context.Context, string, string) error { device.writes++; return nil }
	err := keeper.Set(context.Background(), "appearance", "yes")
	if err == nil || errors.Is(err, protocol.ErrNotSent) || !strings.Contains(err.Error(), `reports "auto"`) || device.writes != 1 {
		t.Fatalf("%v after %d writes", err, device.writes)
	}
}

func TestDevicesThatShareANameKeepTheirOwnValues(t *testing.T) {
	path, ctx := filepath.Join(t.TempDir(), "settings"), context.Background()
	named := func(device *fakeDevice, name string) *Keeper {
		keeper := device.keeper(path)
		keeper.Identity = func(context.Context) (string, error) { return name, nil }
		return keeper
	}
	first, second := newDevice(), newDevice()
	second.values["appearance"] = "no"
	if err := named(first, "Pixel/1").Set(ctx, "appearance", "yes"); err != nil {
		t.Fatal(err)
	}
	if err := named(second, "Pixel_2").Restore(ctx); err != nil || second.writes != 0 {
		t.Fatalf("another device got %d writes: %v", second.writes, err)
	}
	if err := named(first, "Pixel/1").Restore(ctx); err != nil || first.values["appearance"] != "auto" {
		t.Fatalf("%v, %v", first.values, err)
	}
}
