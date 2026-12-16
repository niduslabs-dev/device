package ios

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestIOSRecoveryKeepsMarkerUntilRemovalIsVerified(t *testing.T) {
	directory := t.TempDir()
	lock, err := os.OpenFile(filepath.Join(directory, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	marker := lock.Name() + ".ios"
	if err := os.Mkdir(marker, 0700); err != nil {
		t.Fatal(err)
	}
	xcrun := filepath.Join(directory, "xcrun")
	if err := os.WriteFile(xcrun, []byte("#!/bin/sh\n[ \"$2\" = uninstall ]\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	if _, err := New("test-device", lock); err == nil {
		t.Fatal("recovery succeeded without an app inventory")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("recovery removed its marker: %v", err)
	}
}
