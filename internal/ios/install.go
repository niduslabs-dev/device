package ios

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"niduslabs.dev/device/internal/protocol"
)

// install puts a simulator build on the simulator. An app that is already there is replaced and
// keeps its data.
func (b *iosBackend) install(ctx context.Context, path string) (protocol.Result, error) {
	bundle, err := simulatorBuild(ctx, path, hostArchitecture(runtime.GOARCH))
	if err != nil {
		return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	output, err := b.simctl(ctx, "install", b.device, path).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return protocol.Result{}, ctx.Err()
		}
		return protocol.Result{}, fmt.Errorf("%w: the simulator refused %s: %s", protocol.ErrNotSent, filepath.Base(path), strings.TrimSpace(string(output)))
	}
	return protocol.Result{Text: "Installed " + bundle}, nil
}

func hostArchitecture(goarch string) string {
	if goarch == "amd64" {
		return "x86_64"
	}
	return goarch
}

// simulatorBuild checks that path is an app that can run on a simulator of this architecture, and
// returns its bundle id.
func simulatorBuild(ctx context.Context, path, architecture string) (string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".app":
	case ".ipa":
		return "", fmt.Errorf("an .ipa is built for iPhones and doesn't run on a simulator. Build the app for the simulator and install its .app")
	case ".apk":
		return "", fmt.Errorf("an .apk is an Android app, and this session holds an iOS simulator")
	default:
		return "", fmt.Errorf("install takes a .app built for the simulator")
	}
	if info, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("there is no app at %s", path)
	} else if !info.IsDir() {
		return "", fmt.Errorf("%s is a file. A .app is a folder", path)
	}
	plist := filepath.Join(path, "Info.plist")
	read := func(key string) (string, error) {
		output, err := exec.CommandContext(ctx, "plutil", "-extract", key, "raw", "-o", "-", plist).Output()
		return strings.TrimSpace(string(output)), err
	}
	bundle, err := read("CFBundleIdentifier")
	executable, execErr := read("CFBundleExecutable")
	if err != nil || execErr != nil || bundle == "" || executable == "" {
		return "", fmt.Errorf("%s has no Info.plist with a bundle id and an executable", path)
	}
	if platform, err := read("CFBundleSupportedPlatforms.0"); err == nil && platform != "iPhoneSimulator" {
		return "", fmt.Errorf("%s is built for %s. A simulator needs a build for iPhoneSimulator", filepath.Base(path), platform)
	}
	output, err := exec.CommandContext(ctx, "lipo", "-archs", filepath.Join(path, executable)).Output()
	if err != nil {
		return "", fmt.Errorf("%s has no readable executable %q", path, executable)
	}
	if architectures := strings.Fields(string(output)); !slices.Contains(architectures, architecture) {
		return "", fmt.Errorf("%s is built for %s and this Mac's simulators run %s", filepath.Base(path), strings.Join(architectures, " and "), architecture)
	}
	return bundle, nil
}
