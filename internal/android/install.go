package android

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// install puts an APK on the device. An app that is already there is replaced and keeps its data.
// Nothing is ever uninstalled to make an install go through.
func (a *androidBackend) install(ctx context.Context, path string) (protocol.Result, error) {
	if err := apkFile(path); err != nil {
		return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	// The ADB server outlives this command, so it must not start as a child that holds the lock.
	if _, err := a.run(ctx, "get-state"); err != nil {
		return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	command := exec.CommandContext(ctx, "adb", "-s", a.serial, "install", "--no-incremental", "-r", path)
	command.ExtraFiles = []*os.File{a.lock}
	command.WaitDelay = 2 * time.Second
	output, err := command.CombinedOutput()
	if err == nil {
		return protocol.Result{Text: "Installed " + filepath.Base(path)}, nil
	}
	if ctx.Err() != nil {
		return protocol.Result{}, ctx.Err()
	}
	if reason, refused := installRefusal(filepath.Base(path), string(output)); refused {
		return protocol.Result{}, fmt.Errorf("%w: %s", protocol.ErrNotSent, reason)
	}
	return protocol.Result{}, fmt.Errorf("adb install: %w: %s", err, strings.TrimSpace(string(output)))
}

func apkFile(path string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".apk":
	case ".aab":
		return fmt.Errorf("an .aab is for uploading to Play and can't be installed. Build an .apk")
	case ".app", ".ipa":
		return fmt.Errorf("that is an iOS app, and this session holds an Android device. install takes an .apk")
	default:
		return fmt.Errorf("install takes an .apk")
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return fmt.Errorf("there is no file at %s", path)
	}
	return nil
}

var installFailure = regexp.MustCompile(`INSTALL_(?:PARSE_)?FAILED_[A-Z_]+`)

// installRefusal explains adb's output when it says the package manager turned the APK down.
func installRefusal(name, output string) (string, bool) {
	code := installFailure.FindString(output)
	switch code {
	case "":
		return "", false
	case "INSTALL_FAILED_UPDATE_INCOMPATIBLE":
		return name + " is signed with a different key than the app that is installed, so nothing was installed. " +
			"Sign it with the same key. Uninstalling the app first would delete its data, and device doesn't do that.", true
	case "INSTALL_FAILED_NO_MATCHING_ABIS":
		return name + " has no native code for this device's architecture, so nothing was installed.", true
	case "INSTALL_FAILED_VERSION_DOWNGRADE":
		return name + " has a lower version code than the app that is installed, so nothing was installed.", true
	case "INSTALL_FAILED_OLDER_SDK":
		return name + " needs a newer Android than this device has, so nothing was installed.", true
	case "INSTALL_FAILED_INVALID_APK", "INSTALL_PARSE_FAILED_NOT_APK", "INSTALL_PARSE_FAILED_UNEXPECTED_EXCEPTION":
		return name + " is not a valid APK, so nothing was installed.", true
	}
	return "Android refused " + name + " with " + code + ", so nothing was installed.", true
}
