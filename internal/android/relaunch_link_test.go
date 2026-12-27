package android

import (
	"context"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestRelaunchWithALinkGoesToTheOpenedAppOnly(t *testing.T) {
	a, calls := openFakeEmulator(t, `case "$*" in *resolve-activity*) echo com.example.app/.Main ;; esac`)
	a.app = "com.example.app"
	result, err := a.Call(context.Background(), protocol.Command{Op: "relaunch", App: "app://it's?a=1&b=2"})
	if err != nil || result.Launch != protocol.LaunchQuiet || a.app != "com.example.app" {
		t.Fatalf("%+v, %v", result, err)
	}
	stopped := strings.Index(calls(), "am force-stop com.example.app")
	started := strings.Index(calls(), `am start -a android.intent.action.VIEW -d 'app://it'\''s?a=1&b=2' -p com.example.app`)
	if stopped < 0 || started < stopped || strings.Contains(calls(), "monkey") {
		t.Fatalf("calls:\n%s", calls())
	}
}

func TestRelaunchWithALinkFailures(t *testing.T) {
	const opens = `case "$*" in *resolve-activity*) echo com.example.app/.Main ;; `
	for _, test := range []struct{ name, app, script, code, message string }{
		{"no app opened", "", opens + "esac", "not_sent", "open an app first"},
		{"the app doesn't open it", "com.example.app", `case "$*" in *resolve-activity*) echo No activity found ;; esac`, "not_sent", "does not open that link"},
		{"Android refuses", "com.example.app", opens + `*"am start"*) echo Error: no ;; esac`, "outcome_unknown", "did not confirm"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, calls := openFakeEmulator(t, test.script)
			a.app = test.app
			response := execute(a, protocol.Request{Op: "relaunch", App: "app://x?token=4242", Link: true})
			if response.Failure == nil || response.Failure.Code != test.code || !strings.Contains(response.Failure.Message, test.message) || strings.Contains(response.Failure.Message, "4242") {
				t.Fatalf("got %+v", response.Failure)
			}
			if test.code == "not_sent" && (strings.Contains(calls(), "force-stop") || strings.Contains(calls(), "am start")) {
				t.Fatalf("calls:\n%s", calls())
			}
		})
	}
}
