// Package settings changes settings that belong to a whole device and puts them back.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	// RestoreTimeout is for putting back everything a session changed.
	RestoreTimeout = 10 * time.Second
	// confirmWait is how long a device has to report a value it was just given.
	confirmWait = 2 * time.Second
	confirmPoll = 100 * time.Millisecond
)

// Keeper changes a device's settings. It writes the value a setting had to a file before the first
// change and removes it once the value is back, so a value outlives a runner that is killed.
type Keeper struct {
	// Path is the file of original values. Identity, where set, tells apart devices that take
	// turns under one name, such as emulators on one port, and gives each its own file.
	Path     string
	Identity func(context.Context) (string, error)
	// Read returns a setting as the device words it, and Write takes it in the same words.
	Read  func(ctx context.Context, name string) (string, error)
	Write func(ctx context.Context, name, value string) error
}

// RestoreError says that settings are still changed. Their original values are kept.
type RestoreError struct {
	names []string
	err   error
}

func (e *RestoreError) Error() string {
	what := "the settings"
	if len(e.names) > 0 {
		what = "the " + strings.ReplaceAll(strings.Join(e.names, " and the "), "-", " ")
	}
	return fmt.Sprintf("%s that a session changed could not be put back: %v. The next use of this device tries again", what, e.err)
}

func (e *RestoreError) Unwrap() error { return e.err }

// Set changes a setting to a value in the device's words. An error wraps ErrNotSent when nothing
// was changed.
func (k *Keeper) Set(ctx context.Context, name, value string) error {
	path, err := k.file(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	originals, err := load(path)
	if err != nil {
		return fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	if _, saved := originals[name]; !saved {
		original, err := k.Read(ctx, name)
		if err != nil {
			return fmt.Errorf("%w: the current %s could not be read, so it could not be put back later: %w", protocol.ErrNotSent, name, err)
		}
		originals[name] = original
		if err := save(path, originals); err != nil {
			return fmt.Errorf("%w: the current %s could not be saved: %w", protocol.ErrNotSent, name, err)
		}
	}
	return k.apply(ctx, name, value)
}

// Restore puts back every setting that was changed and not put back yet. A failure is a RestoreError.
func (k *Keeper) Restore(ctx context.Context) error {
	if !k.anySaved() {
		return nil
	}
	path, err := k.file(ctx)
	if err != nil {
		return &RestoreError{err: err}
	}
	originals, err := load(path)
	if err != nil {
		return &RestoreError{err: err}
	}
	var failed []string
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(originals)) {
		original := originals[name]
		err := k.apply(ctx, name, original)
		if err == nil {
			delete(originals, name)
			err = save(path, originals)
		}
		if err != nil {
			originals[name] = original
			failed, errs = append(failed, name), append(errs, err)
		}
	}
	if len(failed) > 0 {
		return &RestoreError{names: failed, err: errors.Join(errs...)}
	}
	return nil
}

// anySaved reports whether there may be values to put back, without asking the device anything.
func (k *Keeper) anySaved() bool {
	entries, err := os.ReadDir(filepath.Dir(k.Path))
	return err != nil || slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return strings.HasPrefix(entry.Name(), filepath.Base(k.Path))
	})
}

// apply writes a value and waits until the device reports it.
func (k *Keeper) apply(ctx context.Context, name, value string) error {
	if err := k.Write(ctx, name, value); err != nil {
		return err
	}
	for deadline := time.Now().Add(confirmWait); ; {
		now, err := k.Read(ctx, name)
		if err == nil && now == value {
			return nil
		}
		if err == nil {
			err = fmt.Errorf("the device was given %q for its %s and reports %q", value, name, now)
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(confirmPoll)
	}
}

var unsafeInAName = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

func (k *Keeper) file(ctx context.Context) (string, error) {
	if k.Identity == nil {
		return k.Path, nil
	}
	identity, err := k.Identity(ctx)
	if err != nil {
		return "", err
	}
	return k.Path + "-" + unsafeInAName.ReplaceAllString(identity, "_"), nil
}

func load(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var originals map[string]string
	if json.Unmarshal(data, &originals) != nil || originals == nil {
		return nil, fmt.Errorf("the saved original settings in %s are unreadable. Set the device by hand and delete that file", path)
	}
	return originals, nil
}

// save replaces the file, and returns once it would survive a crash. No values means no file.
func save(path string, originals map[string]string) error {
	directory := filepath.Dir(path)
	if len(originals) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return syncDirectory(directory)
	}
	data, err := json.Marshal(originals)
	if err != nil {
		return err
	}
	// The name must not start like path, or Restore would count it as saved values.
	file, err := os.CreateTemp(directory, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return syncDirectory(directory)
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}
