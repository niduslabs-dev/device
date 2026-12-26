package android

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

// openTapsHelper opens a backend whose helper logs each request and answers it with the shell command.
func openTapsHelper(t *testing.T, answer string) (*androidBackend, func() string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "requests")
	t.Setenv("NIDUS_TEST_REQUESTS", log)
	fakeADB(t, `echo "ready 1"
answer() { printf '%s %s %s\n%s' "$1" "$id" "${#2}" "$2"; }
while read line; do
printf '%s\n' "$line" >>"$NIDUS_TEST_REQUESTS"
id=${line%% *}
`+answer+`
done`)
	return openFakeAndroid(t), func() string {
		requests, _ := os.ReadFile(log)
		return string(requests)
	}
}

var threeTaps = []protocol.TapPoint{{X: 10, Y: 20}, {X: 30, Y: 40, Hold: 800 * time.Millisecond}, {X: 10, Y: 20}}

func TestAndroidTapsAreOneRequest(t *testing.T) {
	a, requests := openTapsHelper(t, `answer ok "live
5000 5101 6003"`)
	result, err := a.Call(context.Background(), protocol.Command{Op: "taps", Taps: threeTaps, Gap: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if got := requests(); got != "1 taps 100 10,20,0 30,40,800 10,20,0\n" {
		t.Fatalf("requests were %q", got)
	}
	want := []time.Duration{5000 * time.Millisecond, 5101 * time.Millisecond, 6003 * time.Millisecond}
	if result.Inert || result.Note != "" || result.TapsSent.Unwatched || result.TapsSent.StoppedAfter != 0 || !reflect.DeepEqual(result.TapsSent.Downs(), want) {
		t.Fatalf("got %+v, downs %v", result, result.TapsSent.Downs())
	}
}

func TestAndroidTapsStopEarly(t *testing.T) {
	a, requests := openTapsHelper(t, `answer ok "live
5000 5101
another window opened"`)
	result, err := a.Call(context.Background(), protocol.Command{Op: "taps", Taps: threeTaps, Gap: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if result.TapsSent.StoppedAfter != 2 || len(result.TapsSent.Downs()) != 2 || !strings.Contains(result.Note, "stopped because another window opened. ") {
		t.Fatalf("got %+v", result)
	}
	if got := strings.Count(requests(), "\n"); got != 1 {
		t.Fatalf("the helper got %d requests", got)
	}
}

func TestAndroidTapsOutcomes(t *testing.T) {
	for name, test := range map[string]struct {
		answer  string
		notSent bool
		says    string
	}{
		"refused":       {`answer unsent "a system dialog appeared"`, true, "a system dialog appeared"},
		"failed midway": {`answer err "tap 3 of 3, with 2 sent before it: the touch was not accepted"`, false, "with 2 sent before it"},
		"bad answer":    {`answer ok "nonsense"`, false, "could not be read"},
		"no answer":     {`:`, false, "no answer"},
		"helper died":   {`exit 7`, false, "no answer"},
		"missing a touch": {`answer ok "live
5000 5100"`, false, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			a, requests := openTapsHelper(t, test.answer)
			ctx := context.Background()
			if name == "no answer" {
				// A run is refused when its deadline is too near, so the deadline here is a cancel.
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				time.AfterFunc(300*time.Millisecond, cancel)
			}
			_, err := a.Call(ctx, protocol.Command{Op: "taps", Taps: threeTaps, Gap: 100 * time.Millisecond})
			if err == nil || errors.Is(err, protocol.ErrNotSent) != test.notSent || !strings.Contains(err.Error(), test.says) {
				t.Fatalf("got %v", err)
			}
			if got := strings.Count(requests(), "taps"); got != 1 {
				t.Fatalf("the taps were asked for %d times", got)
			}
		})
	}
}

func TestAndroidTapsNotSent(t *testing.T) {
	a, requests := openTapsHelper(t, `answer ok ""`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for name, taps := range map[string][]protocol.TapPoint{
		"none":     nil,
		"negative": {{X: -1, Y: 2}},
		"too long": {{X: 1, Y: 2, Hold: 2 * time.Second}, {X: 1, Y: 2}},
	} {
		if _, err := a.Call(ctx, protocol.Command{Op: "taps", Taps: taps, Gap: 100 * time.Millisecond}); !errors.Is(err, protocol.ErrNotSent) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if got := requests(); got != "" {
		t.Fatalf("the helper got %q", got)
	}
}

func TestParseTaps(t *testing.T) {
	for answer, valid := range map[string]bool{
		"live\n1 2 3":       true,
		"inert\n1 2 3":      true,
		"live\n1 2\ngone":   true,
		"live\n1 2 3\ngone": false,
		"live\n1 2":         false,
		"live\n1 2 3 4":     false,
		"live\n\ngone":      false,
		"live\n1 x 3":       false,
		"other\n1 2 3":      false,
		"live":              false,
		"":                  false,
	} {
		result, err := parseTaps(answer, 3)
		if (err == nil) != valid {
			t.Errorf("%q: %v", answer, err)
		}
		if valid && result.Inert != strings.HasPrefix(answer, "inert") {
			t.Errorf("%q: inert is %v", answer, result.Inert)
		}
	}
}

func TestAndroidKeysOfTheKeyboard(t *testing.T) {
	a, requests := openTapsHelper(t, `case "$line" in
*keys) answer ok 'letters
<hierarchy><node class="key" content-desc="5" takes="true" bounds="[10,20][30,40]"/></hierarchy>' ;;
*) answer ok "live
5000 5100 5200" ;;
esac`)
	keyboard, err := a.Keys(context.Background())
	keys := keyboard.Keys
	if err != nil || !keyboard.Editable || !keyboard.Letters || len(keys) != 1 || keys[0].Label != "5" || keys[0].X != 10 || keys[0].Height != 20 || !keys[0].Blocks {
		t.Fatalf("got %+v, %v", keys, err)
	}
	if _, err := a.Call(context.Background(), protocol.Command{Op: "taps", Taps: []protocol.TapPoint{{X: 20, Y: 30, Key: true}, {Press: "4"}, {Press: "Delete"}}, Gap: 100 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if got := requests(); got != "1 keys\n2 taps 100 20,30,0,key 0,0,0,press,52 0,0,0,press,delete\n" {
		t.Fatalf("requests were %q", got)
	}
}

func TestAndroidKeysWithoutAKeyboard(t *testing.T) {
	a, _ := openTapsHelper(t, `answer ok none`)
	if _, err := a.Keys(context.Background()); !errors.Is(err, protocol.ErrNoKeyboard) {
		t.Fatalf("got %v", err)
	}
}
