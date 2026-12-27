package ios

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

// fakeApps makes simctl list two apps: com.example.app opens app: and both: links, com.example.other
// opens other: and both: links. script runs for every other simctl call.
func fakeApps(t *testing.T, script string) (calls func() string) {
	t.Helper()
	calls = fakeSimctl(t, `if [ "$2" = listapps ]; then echo '{"com.example.app":{"Path":"/apps/app"},"com.example.other":{"Path":"/apps/other"}}'; exit 0; fi
`+script)
	plutil := `#!/bin/sh
case "$*" in
-convert*) /bin/cat ;;
*/apps/app/Info.plist) echo '[{"CFBundleURLSchemes":["app","both"]}]' ;;
*/apps/other/Info.plist) echo '[{"CFBundleURLSchemes":["other","both"]}]' ;;
esac
`
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "plutil"), []byte(plutil), 0700); err != nil {
		t.Fatal(err)
	}
	return calls
}

func TestRelaunchWithALinkStopsTheAppAndLetsTheLinkStartIt(t *testing.T) {
	backend, sent := fakeRunner(t)
	backend.device, backend.app = "SIM", "com.example.app"
	calls := fakeApps(t, "exit 0")
	result, err := backend.Call(context.Background(), protocol.Command{Op: "relaunch", App: "app://friends?a=1"})
	if err != nil || result.Launch != protocol.LaunchQuiet {
		t.Fatalf("%+v, %v", result, err)
	}
	stopped := strings.Index(calls(), "simctl terminate SIM com.example.app")
	opened := strings.Index(calls(), "simctl openurl SIM app://friends?a=1")
	if stopped < 0 || opened < stopped {
		t.Fatalf("simctl calls:\n%s", calls())
	}
	if op := <-sent; op != "open" || backend.app != "com.example.app" || backend.appStopped {
		t.Fatalf("the runner got %q for %s", op, backend.app)
	}
}

func TestRelaunchWithALinkRefusesBeforeStopping(t *testing.T) {
	for _, test := range []struct{ name, app, link, message string }{
		{"no app opened", "", "app://x", "open an app first"},
		{"the link of another app", "com.example.app", "other://x", "links open com.example.other, not com.example.app"},
		{"a web page", "com.example.app", "https://example.com", "links open com.apple.mobilesafari"},
		{"a link nothing opens", "com.example.app", "none://x", "no app on the simulator opens none: links"},
		{"a link of two apps", "com.example.app", "both://x", "more than one app"},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, sent := fakeRunner(t)
			backend.app = test.app
			calls := fakeApps(t, "exit 0")
			_, err := backend.Call(context.Background(), protocol.Command{Op: "relaunch", App: test.link + "?token=4242"})
			if !errors.Is(err, protocol.ErrNotSent) || !strings.Contains(err.Error(), test.message) || strings.Contains(err.Error(), "4242") {
				t.Fatalf("got %v", err)
			}
			if strings.Contains(calls(), "terminate") || strings.Contains(calls(), "openurl") || len(sent) != 0 || backend.appStopped {
				t.Fatalf("simctl calls:\n%s", calls())
			}
		})
	}
}

func TestAFailedLinkLeavesTheAppStopped(t *testing.T) {
	backend, sent := fakeRunner(t)
	backend.app = "com.example.app"
	fakeApps(t, `[ "$2" != openurl ]`)
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "relaunch", App: "app://x"}); err == nil || errors.Is(err, protocol.ErrNotSent) {
		t.Fatalf("got %v", err)
	}
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "snapshot"}); !errors.Is(err, protocol.ErrNotSent) || len(sent) != 0 {
		t.Fatalf("a read of the stopped app: %v", err)
	}
}
