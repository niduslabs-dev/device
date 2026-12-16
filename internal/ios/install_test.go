package ios

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSimulatorBuildRefusals(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("reads apps with plutil and lipo")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	app := func(platform string) string {
		path := filepath.Join(t.TempDir(), "Probe.app")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		plist := `<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>dev.example.probe</string>` +
			`<key>CFBundleExecutable</key><string>Probe</string>` +
			`<key>CFBundleSupportedPlatforms</key><array><string>` + platform + `</string></array></dict></plist>`
		if err := os.WriteFile(filepath.Join(path, "Info.plist"), []byte(plist), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Probe"), binary, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	host := hostArchitecture(runtime.GOARCH)
	for _, test := range []struct {
		name, path, architecture, want string
	}{
		{"ipa", "/builds/Probe.ipa", host, "doesn't run on a simulator"},
		{"apk", "/builds/probe.apk", host, "Android app"},
		{"zip", "/builds/probe.zip", host, "takes a .app"},
		{"missing", "/builds/nothing/Probe.app", host, "there is no app"},
		{"empty folder", func() string {
			path := filepath.Join(t.TempDir(), "Empty.app")
			os.Mkdir(path, 0700)
			return path
		}(), host, "no Info.plist"},
		{"device build", app("iPhoneOS"), host, "built for iPhoneOS"},
		{"wrong architecture", app("iPhoneSimulator"), "mips", "simulators run mips"},
		{"fits", app("iPhoneSimulator"), host, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			bundle, err := simulatorBuild(context.Background(), test.path, test.architecture)
			if test.want == "" {
				if err != nil || bundle != "dev.example.probe" {
					t.Fatalf("bundle = %q, err = %v", bundle, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want one with %q", err, test.want)
			}
		})
	}
}
