package android

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

// openFakeEmulator is an emulator whose adb logs its calls and runs the script for each one that
// isn't the helper's. The helper logs its requests in the same file.
func openFakeEmulator(t *testing.T, script string) (*androidBackend, func() string) {
	t.Helper()
	directory := fakeADB(t, "")
	body := `#!/bin/sh
d="` + directory + `"
[ "$1" = start-server ] && exit 0
if [ "$3 $4" = "shell -T" ]; then
  echo "ready 1"
  body='<hierarchy package="com.example.app"><node class="android.view.View" bounds="[0,0][1000,2000]"/></hierarchy>'
  while read id op rest; do
    echo "helper $op $rest" >> "$d/calls"
    case $op in
    snapshot|peek) printf 'ok %s %s\n%s' "$id" "${#body}" "$body" ;;
    *) printf 'ok %s 0\n' "$id" ;;
    esac
  done
  exit 0
fi
printf '%s\n' "$*" >> "$d/calls"
` + script + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return openFakeAndroid(t), func() string { return adbCalls(t, directory) }
}

func TestStopForceStopsOnce(t *testing.T) {
	for _, test := range []struct{ name, script, want string }{
		{"running", `[ "$4" = pidof ] && echo 812`, "Stopped com.example.app"},
		{"not running", `[ "$4" = pidof ] && exit 1`, "com.example.app was not running"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, calls := openFakeEmulator(t, test.script)
			a.app = "com.example.app"
			result, err := a.Call(context.Background(), protocol.Command{Op: "stop"})
			if err != nil || result.Text != test.want {
				t.Fatalf("%+v, %v", result, err)
			}
			if strings.Count(calls(), "am force-stop com.example.app") != 1 || strings.Contains(calls(), "pm clear") || strings.Contains(calls(), "monkey") {
				t.Fatalf("calls:\n%s", calls())
			}
		})
	}
}

func TestStopFailures(t *testing.T) {
	for _, test := range []struct{ name, app, script, code, message string }{
		{"nothing opened", "", "", "not_sent", "name one: stop <package>"},
		{"not a package", "$(reboot)", "", "not_sent", "takes a package name"},
		{"not installed", "com.example.app", `[ "$4" = pm ] && exit 1`, "not_sent", "is not installed"},
		{"adb fails", "com.example.app", `[ "$5" = force-stop ] && exit 1`, "outcome_unknown", "may or may not"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, calls := openFakeEmulator(t, test.script)
			response := execute(a, protocol.Request{Op: "stop", App: test.app})
			if response.Failure == nil || response.Failure.Code != test.code || !strings.Contains(response.Failure.Message, test.message) {
				t.Fatalf("got %+v", response.Failure)
			}
			if test.code == "not_sent" && strings.Contains(calls(), "force-stop") {
				t.Fatalf("calls:\n%s", calls())
			}
		})
	}
}

func TestVerticalSwipesStayInTheMiddleOfTheScreen(t *testing.T) {
	for direction, want := range map[string]string{
		"up":   "helper swipe 500 1500 500 500 400",
		"down": "helper swipe 500 500 500 1500 400",
		"left": "helper swipe 850 1000 150 1000 250",
	} {
		a, calls := openFakeEmulator(t, "")
		result, err := a.Call(context.Background(), protocol.Command{Op: "swipe", Direction: direction})
		if err != nil || result.Inert != (direction != "down") {
			t.Fatalf("%s: %+v, %v", direction, result, err)
		}
		if strings.Count(calls(), "helper swipe") != 1 || !strings.Contains(calls(), want+"\n") {
			t.Fatalf("%s, want %q:\n%s", direction, want, calls())
		}
	}
}

func TestAScrollWithPointsGoesThere(t *testing.T) {
	a, calls := openFakeEmulator(t, "")
	result, err := a.Call(context.Background(), protocol.Command{Op: "scroll", Direction: "down", X: 500, Y: 1200, X2: 500, Y2: 600})
	if err != nil || !result.Inert {
		t.Fatalf("%+v, %v", result, err)
	}
	if strings.Count(calls(), "helper swipe") != 1 || !strings.Contains(calls(), "helper swipe 500 1200 500 600 400\n") {
		t.Fatalf("calls:\n%s", calls())
	}
}
