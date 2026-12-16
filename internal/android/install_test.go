package android

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPKFile(t *testing.T) {
	present := filepath.Join(t.TempDir(), "probe.apk")
	if err := os.WriteFile(present, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		present: "", "/nowhere/probe.apk": "no file", "/b/app.aab": ".aab",
		"/b/App.app": "iOS app", "/b/App.ipa": "iOS app", "/b/notes.txt": "takes an .apk",
	} {
		err := apkFile(path)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", path, err, want)
		}
	}
}

func TestInstallRefusal(t *testing.T) {
	for output, want := range map[string]string{
		"Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: signatures do not match]":    "different key",
		"Failure [INSTALL_FAILED_NO_MATCHING_ABIS: Failed to extract native libs]": "architecture",
		"Failure [INSTALL_FAILED_VERSION_DOWNGRADE]":                               "lower version code",
		"Failure [INSTALL_PARSE_FAILED_NOT_APK: nope]":                             "not a valid APK",
		"Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE]":                            "INSTALL_FAILED_INSUFFICIENT_STORAGE",
	} {
		reason, refused := installRefusal("probe.apk", output)
		if !refused || !strings.Contains(reason, want) {
			t.Errorf("%s: %q, want %q", output, reason, want)
		}
	}
	if _, refused := installRefusal("probe.apk", "adb: device offline"); refused {
		t.Error("a lost connection is not a refusal, the outcome is unknown")
	}
}
