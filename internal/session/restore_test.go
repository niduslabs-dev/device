package session

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/settings"
)

const fixtureUnrestored = "NIDUS_DEVICE_TEST_UNRESTORED"

// unrestoredBackend is a backend that can't put back a device's settings.
type unrestoredBackend struct{ fakeBackend }

func (unrestoredBackend) RestoreProblem() error {
	directory, err := stateDir()
	if err != nil {
		return err
	}
	keeper := settings.Keeper{
		Path:  filepath.Join(directory, "settings"),
		Read:  func(context.Context, string) (string, error) { return "light", nil },
		Write: func(context.Context, string, string) error { return errors.New("the device said no") },
	}
	keeper.Set(context.Background(), protocol.Appearance, "dark")
	return keeper.Restore(context.Background())
}

func (b unrestoredBackend) Close() error { return b.RestoreProblem() }

func TestDoneSaysWhatWasNotPutBack(t *testing.T) {
	useFixture(t, "1m")
	t.Setenv(fixtureUnrestored, "1")
	id, device, err := Use("android:emulator-5554", "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	if problem := Problem(id); !strings.Contains(problem, "the appearance that a session changed could not be put back") {
		t.Fatalf("use did not say what an earlier session left: %q", problem)
	}
	_, err = Done(id)
	if codeOf(err) != "not_restored" || !strings.Contains(err.Error(), "Released android:emulator-5554, but the appearance") || !strings.Contains(err.Error(), "the device said no") {
		t.Fatalf("done: %v", err)
	}
	_, lockpath, _ := paths(device)
	if held, err := lockHeld(lockpath); err != nil || held {
		t.Fatalf("the device is still held: %v, %v", held, err)
	}
	if _, err := Call(id, protocol.Request{Op: "see"}); codeOf(err) != "session_done" || !strings.Contains(err.Error(), "could not be put back") {
		t.Fatalf("call after done: %v", err)
	}
}

func TestAnExpiredSessionSaysWhatWasNotPutBack(t *testing.T) {
	useFixture(t, "400ms")
	t.Setenv(fixtureUnrestored, "1")
	id, device, err := Use("android:emulator-5554", "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, lockpath, _ := paths(device)
	time.Sleep(400 * time.Millisecond)
	awaitFree(t, lockpath)
	if _, err := Call(id, protocol.Request{Op: "see"}); codeOf(err) != "session_expired" || !strings.Contains(err.Error(), "could not be put back") {
		t.Fatalf("call after expiry: %v", err)
	}
}
