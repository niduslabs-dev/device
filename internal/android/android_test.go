package android

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestAndroidScreenshotPublishesOnlyPNG(t *testing.T) {
	dir := t.TempDir()
	adb := `#!/bin/sh
[ "$*" = "start-server" ] && exit 0
[ "$*" = "-s emulator-5554 exec-out screencap -p" ] || exit 1
/bin/cat "$NIDUS_TEST_SCREENSHOT"
`
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(adb), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	source := filepath.Join(dir, "source")
	t.Setenv("NIDUS_TEST_SCREENSHOT", source)
	path := filepath.Join(dir, "target.png")

	original := []byte("existing screenshot")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("screencap failed"), 0600); err != nil {
		t.Fatal(err)
	}
	backend := androidBackend{serial: "emulator-5554"}
	request := protocol.Request{Op: "screenshot", Path: path}
	if _, err := backend.Call(context.Background(), request); err == nil {
		t.Fatal("invalid screenshot was accepted")
	}
	result, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(result, original) {
		t.Fatalf("existing screenshot changed: %q, %v", result, err)
	}

	var valid bytes.Buffer
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, valid.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	capture, err := backend.Call(context.Background(), request)
	if err != nil || capture.Path != path {
		t.Fatalf("screenshot path is %q: %v", capture.Path, err)
	}
	result, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(result, valid.Bytes()) {
		t.Fatalf("screenshot bytes did not match: %v", err)
	}
	temp, err := filepath.Glob(filepath.Join(dir, ".nidus-screenshot-*"))
	if err != nil || len(temp) != 0 {
		t.Fatalf("temporary screenshots: %v, %v", temp, err)
	}
}
