package android

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

var errBusy = errors.New("device busy")

func flock(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errBusy
	}
	return err
}

func TestADBRetainsDeviceAfterRunnerDies(t *testing.T) {
	const processFixture = "NIDUS_DEVICE_ADB_PROCESS_FIXTURE"
	if directory := os.Getenv(processFixture); directory != "" {
		lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if err := flock(lock); err != nil {
			t.Fatal(err)
		}
		backend, err := New("emulator-5554", lock)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := backend.Call(ctx, protocol.Command{Op: "open", App: "com.example.app"}); err != nil {
			t.Fatal(err)
		}
		return
	}

	directory := t.TempDir()
	adb := filepath.Join(directory, "adb")
	if err := os.WriteFile(adb, []byte("#!/bin/sh\nd=\"$NIDUS_DEVICE_ADB_PROCESS_FIXTURE\"\nif [ \"$1\" = start-server ]; then\n  if { true >&3; } 2>/dev/null; then : > \"$d/leaked\"; fi\n  : > \"$d/started\"\n  exit 0\nfi\ncase \"$3 $4\" in\n\"shell -T\") echo 'ready 1'; exec /bin/cat >/dev/null ;;\n\"shell pm\") : > \"$d/ready\"; exec /bin/sleep 2 ;;\nesac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	runner := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestADBRetainsDeviceAfterRunnerDies$")
	runner.Env = append(os.Environ(), processFixture+"="+directory, "PATH="+directory)
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if runner.ProcessState == nil {
			runner.Process.Kill()
			runner.Wait()
		}
	})
	for {
		if _, err := os.Stat(filepath.Join(directory, "ready")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if ctx.Err() != nil {
			t.Fatal("ADB did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(directory, "started")); err != nil {
		t.Fatalf("ADB server was not started before the locked command: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "leaked")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("ADB server start inherited the device lock")
	}
	if err := runner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := runner.Wait(); err == nil {
		t.Fatal("runner unexpectedly exited normally")
	}
	if err := flock(lock); !errors.Is(err, errBusy) {
		t.Fatalf("expected a live ADB command to hold the lock after runner death, got %v", err)
	}
	for {
		err := flock(lock)
		if err == nil {
			return
		}
		if ctx.Err() != nil || !errors.Is(err, errBusy) {
			t.Fatalf("lock did not recover after ADB exit: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAndroidHelperHoldsDeviceUntilItExits(t *testing.T) {
	const processFixture = "NIDUS_DEVICE_HELPER_PROCESS_FIXTURE"
	if directory := os.Getenv(processFixture); directory != "" {
		lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if err := flock(lock); err != nil {
			t.Fatal(err)
		}
		if _, err := New("emulator-5554", lock); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "ready"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		return
	}

	// The fake helper takes a second to exit after its stdin closes.
	directory := fakeADB(t, `echo "ready 1"
/bin/cat >/dev/null
: > "$d/eof"
/bin/sleep 1`)
	lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	runner := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAndroidHelperHoldsDeviceUntilItExits$")
	runner.Env = append(os.Environ(), processFixture+"="+directory)
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if runner.ProcessState == nil {
			runner.Process.Kill()
			runner.Wait()
		}
	})
	waitFor := func(name string) {
		t.Helper()
		for {
			if _, err := os.Stat(filepath.Join(directory, name)); err == nil {
				return
			}
			if ctx.Err() != nil {
				t.Fatalf("%s did not appear", name)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitFor("ready")
	if err := flock(lock); !errors.Is(err, errBusy) {
		t.Fatalf("expected the reservation to hold the lock, got %v", err)
	}
	if err := runner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	runner.Wait()
	waitFor("eof")
	if err := flock(lock); !errors.Is(err, errBusy) {
		t.Fatalf("expected the helper to hold the lock until it exits, got %v", err)
	}
	for {
		err := flock(lock)
		if err == nil {
			return
		}
		if ctx.Err() != nil || !errors.Is(err, errBusy) {
			t.Fatalf("lock did not recover after the helper exited: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
