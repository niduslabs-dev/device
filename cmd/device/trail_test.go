package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/session"
	"niduslabs.dev/device/internal/trail"
)

const (
	fixtureRunner = "NIDUS_DEVICE_TEST_RUNNER"

	trailEmulator = "android:emulator-5554"
	usbPhone      = "3A011FDJH000AB"
	wifiPhone     = "192.168.88.7:40395"
	mutePhone     = "R58M123ABC"
	typedText     = "MARKERq7x"
)

// TestMain lets the test binary act as a session runner, so the trail is written by a real one.
func TestMain(m *testing.M) {
	if os.Getenv(fixtureRunner) != "" && len(os.Args) == 2 && os.Args[1] == session.RunnerArgument {
		if session.RunDetachedWith(openTrailApp) != nil {
			os.Exit(exitFailed)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type trailApp struct {
	dir, title, name string
}

// openTrailApp is a stand-in app. Home opens Details, Refuses can't be touched and Nothing does
// nothing. If the state directory has a file huge, the next read is larger than a trail may be.
func openTrailApp(string, *os.File) (protocol.Backend, error) {
	dir := os.Getenv("NIDUS_DEVICE_STATE_DIR")
	return &trailApp{dir: dir, title: "Start"}, os.WriteFile(filepath.Join(dir, "runner-pid"), []byte(strconv.Itoa(os.Getpid())), 0600)
}

func (a *trailApp) Close() error { return nil }

func (a *trailApp) Call(_ context.Context, command protocol.Command) (protocol.Result, error) {
	switch command.Op {
	case "tap":
		switch {
		case command.Y > 250:
			return protocol.Result{}, fmt.Errorf("%w: it is under a sheet", protocol.ErrNotSent)
		case command.Y < 50:
			a.title = "Details"
		}
	case "fill":
		if command.Y < 150 {
			a.name = command.Text
		}
	case "logs":
		return protocol.Result{Text: "a log line"}, nil
	case "snapshot":
		element := func(role, label, value string, y int) protocol.Element {
			return protocol.Element{Role: role, Label: label, Value: value, ID: label, X: 10, Y: y, Width: 200, Height: 40, Order: y, End: y, Blocks: role != "text"}
		}
		password := element("text-field", "Password", "hunter2hunter2", 160)
		password.Secret = true
		title := a.title
		if os.Remove(filepath.Join(a.dir, "huge")) == nil {
			title = strings.Repeat("x", trail.MaxSession)
		}
		heading := element("text", title, "", 60)
		heading.ID = "heading"
		return protocol.Result{App: "test.app", FrameUnit: "px", Elements: []protocol.Element{
			element("button", "Home", "", 10), heading, element("text-field", "Name", a.name, 110),
			password, element("button", "Nothing", "", 210), element("button", "Refuses", "", 260),
		}}, nil
	}
	return protocol.Result{}, nil
}

// trailFixture gives the test its own state directory, runner and adb, and returns the directory.
func trailFixture(t *testing.T) string {
	t.Helper()
	// Unix socket paths are short, so the state directory can't live under t.TempDir().
	dir, err := os.MkdirTemp("/tmp", "nd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("NIDUS_DEVICE_STATE_DIR", dir)
	t.Setenv("NIDUS_DEVICE_TEST_IDLE", "1m")
	t.Setenv(fixtureRunner, "1")
	adb := `#!/bin/sh
if [ "$1 $2" = "devices -l" ]; then
	printf 'List of devices attached\nemulator-5554 device model:Emu\n` + usbPhone + ` device model:Pixel_8\n` + wifiPhone + ` device model:Pixel_8\n` + mutePhone + ` device model:Mute\n'
	exit
fi
[ "$1 $3 $4 $5" = "-s shell getprop ro.serialno" ] || exit 1
case "$2" in ` + usbPhone + `|` + wifiPhone + `) echo ` + usbPhone + ` ;; esac
`
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "adb"), []byte(adb), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return dir
}

func try(args ...string) (code int, stdout, stderr string) {
	var out, problems strings.Builder
	code = run(args, &out, &problems)
	return code, out.String(), problems.String()
}

func ok(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := try(args...)
	if code != 0 {
		t.Fatalf("device %s: exit %d, %s%s", strings.Join(args, " "), code, stdout, stderr)
	}
	return stdout
}

func reserveApp(t *testing.T, device, owner string) string {
	t.Helper()
	id := strings.TrimSpace(ok(t, "use", device, "--as", owner))
	t.Cleanup(func() { try(id, "done") })
	return id
}

func contains(t *testing.T, text string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in:\n%s", want, text)
		}
	}
}

func lacks(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, not := range unwanted {
		if strings.Contains(text, not) {
			t.Errorf("%q is in:\n%s", not, text)
		}
	}
}

func matches(t *testing.T, text string, patterns ...string) {
	t.Helper()
	for _, pattern := range patterns {
		if !regexp.MustCompile(`(?m)` + pattern).MatchString(text) {
			t.Errorf("/%s/ is not in:\n%s", pattern, text)
		}
	}
}

func fails(t *testing.T, want string, args ...string) {
	t.Helper()
	code, stdout, stderr := try(args...)
	if code != exitFailed || stdout != "" || !strings.Contains(stderr, want) {
		t.Errorf("device %s: exit %d, stdout %q, stderr %q, want %q", strings.Join(args, " "), code, stdout, stderr, want)
	}
}

// saveSession runs the session that most tests look at. Its refs are e1 to e6, from top to bottom.
func saveSession(t *testing.T) {
	t.Helper()
	id := reserveApp(t, trailEmulator, "check me")
	ok(t, id, "open", "test://user:pw@host/path?token=abc")
	ok(t, id, "tap", "e1", "--expect", "Details")
	ok(t, id, "tap", "e5")
	try(id, "tap", "e6")
	try(id, "tap", "e99")
	ok(t, id, "type", "e3", typedText)
	ok(t, id, "type", "e4", typedText+"pw")
	ok(t, id, "wait", "Details", "--timeout", "3")
	ok(t, id, "logs", "--last", "30s")
	ok(t, id, "done")
}

func TestTrailShowsASession(t *testing.T) {
	trailFixture(t)
	saveSession(t)

	matches(t, ok(t, "trail"), `^1  android:emulator-5554  "check me"  \d+ \w+ \d+:\d\d [ap]m  \d+s  9 steps  done$`)

	text := ok(t, "trail", "1")
	matches(t, text,
		`^  1   0:0\d  open test://host/path  \(.*s\)\n      new screen: "Home", "Start", "Name", "Password", "Nothing" and 1 more$`,
		`^  2   \d:\d\d  tap e1 --expect Details  button "Home" at 110,30  \(.*s\)\n`,
		`^  3   \d:\d\d  tap e5  button "Nothing" at 110,230  \(.*s\)\n      no change, not counting a value that was left out$`,
		`^  4   \d:\d\d  tap e6  button "Refuses"  \(.*s\)\n      FAILED not_sent: `,
		`^  5   \d:\d\d  tap e99  \(.*s\)\n      FAILED stale_ref: `,
		`^  6   \d:\d\d  type e3 <text>  text-field "Name" at 110,130  \(.*s\)\n      typed 9 characters\n`,
		`^  7   \d:\d\d  type e4 <text>  text-field "Password" at 110,180  \(.*s\)\n      typed text, its length is left out\n`,
		`^  8   \d:\d\d  wait Details --timeout 3  \(`,
		`^  9   \d:\d\d  logs --last 30s  \(.*s\)\n      10 bytes of logs, not saved$`,
	)
	contains(t, text, `"Start" → "Details"`)
	lacks(t, text, "MISSING", "hunter2", "token", "pw@", "a log line", typedText+"pw", "—")
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, " type ") && strings.Contains(line, typedText) {
			t.Errorf("typed text is in a step: %s", line)
		}
	}
}

func TestTrailShowsAStep(t *testing.T) {
	trailFixture(t)
	saveSession(t)

	tapped := ok(t, "trail", "1", "2")
	matches(t, tapped, `^Step 2 of session 1 on android:emulator-5554, .*, \d:\d\d after the start, took `)
	contains(t, tapped, "Command: tap e1 --expect Details\n", `Element: e1  button  "Home"  at 10,10, 200 wide, 40 high`,
		"Sent to the device: yes, at 110,30\n", "Screen as last printed (test.app):\n", `text  "Start"`,
		"Screen as read just before: not read\n", "Screen after (test.app):\n", `text  "Details"`, `text-field  "Password"  (text left out)`)
	lacks(t, tapped, "hunter2")

	refused := ok(t, "trail", "1", "4")
	contains(t, refused, "Sent to the device: no\n", "FAILED not_sent", "Screen as read just before: the same as printed\n", "Screen after: not read\n")
	contains(t, ok(t, "trail", "1", "5"), "Element: e99 wasn't on the last printed screen\n")
	opened := ok(t, "trail", "1", "1")
	contains(t, opened, "Screen as last printed: not read\n", "without its query")
	lacks(t, ok(t, "trail", "1", "9"), "Sent to the device")

	fails(t, "Session 1 has no saved step 10. It has 9 steps.", "trail", "1", "10")
	fails(t, "There is no saved session 7", "trail", "7")
	fails(t, "There is no saved session 7", "trail", "7", "1")
}

func TestTrailAsJSON(t *testing.T) {
	trailFixture(t)
	if got := ok(t, "trail", "--json"); !strings.Contains(got, `"on":true`) || !strings.Contains(got, `"sessions":[]`) {
		t.Fatalf("got %s", got)
	}
	saveSession(t)
	var list struct {
		On       bool
		Sessions []trail.Summary
	}
	if err := json.Unmarshal([]byte(ok(t, "trail", "--json")), &list); err != nil || !list.On || len(list.Sessions) != 1 || list.Sessions[0].Steps != 9 {
		t.Fatalf("got %+v, %v", list, err)
	}
	var whole struct {
		Number  int
		Owner   string
		Saved   []trail.Step
		Screens []trail.Screen
	}
	if err := json.Unmarshal([]byte(ok(t, "trail", "1", "--json")), &whole); err != nil || whole.Number != 1 || whole.Owner != "check me" || len(whole.Saved) != 9 || len(whole.Screens) < 2 {
		t.Fatalf("got %+v, %v", whole, err)
	}
	var one struct {
		Session                trail.Summary
		Step                   trail.Step
		Printed, Before, After *trail.Screen
	}
	if err := json.Unmarshal([]byte(ok(t, "--json", "trail", "1", "4")), &one); err != nil || one.Session.Number != 1 || one.Step.Number != 4 ||
		one.Step.Code != "not_sent" || one.Printed == nil || one.Before == nil || one.After != nil {
		t.Fatalf("got %+v, %v", one, err)
	}
	code, stdout, stderr := try("trail", "8", "--json")
	if code != exitFailed || !strings.Contains(stdout, `"code":"no_such_session"`) || stderr != "" {
		t.Fatalf("exit %d, %q, %q", code, stdout, stderr)
	}
}

func TestTrailShowsTaps(t *testing.T) {
	trailFixture(t)
	id := reserveApp(t, trailEmulator, "taps")
	ok(t, id, "see")
	contains(t, ok(t, id, "taps", "Nothing:x3", "e5", "--gap", "50ms"), "4 taps, gap 50 ms asked, not measured\n")
	contains(t, ok(t, id, "taps", "Nothing:x3", "--json"), `"taps":{"taps":3,"gap_ms":100,"unmeasured":true}`)
	fails(t, "nothing was sent", id, "taps", "Nothing", typedText)
	fails(t, "at most 50 taps", id, "taps", "Nothing:x51")
	ok(t, id, "done")

	text := ok(t, "trail", "1")
	matches(t, text,
		`^  2   \d:\d\d  taps Nothing:x3 e5 --gap 50ms  button "Nothing", button "Nothing"  \(.*s\)\n      4 taps, gap 50 ms asked, not measured$`,
		`^  3   \d:\d\d  taps Nothing:x3  button`,
		`^  4   \d:\d\d  taps '<targets left out>'|^  4   \d:\d\d  taps <targets left out>  \(.*s\)\n      FAILED stale_ref$`,
	)
	lacks(t, text, typedText)
	contains(t, ok(t, "trail", "1", "2"), `Element: e5  button  "Nothing"  at 110,230`, "Sent to the device: yes\n")
	contains(t, ok(t, "trail", "1", "4"), "Elements: left out", "Sent to the device: no\n")
}

// Steps are lost here by spoiling their lines in the file, because a slow disk can't be had on demand.
func TestTrailShowsGaps(t *testing.T) {
	dir := trailFixture(t)
	saveSession(t)
	path := filepath.Join(dir, "trail", "1.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []int{3, 4, 5, 9} {
		data = []byte(strings.Replace(string(data), fmt.Sprintf(`{"k":"step","n":%d,`, number), `{"k":"step","n":`, 1))
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	matches(t, ok(t, "trail"), `9 steps  done, 4 missing$`)
	text := ok(t, "trail", "1")
	matches(t, text, `^MISSING: steps 3 to 5 weren't saved\n  6 `, `^MISSING: step 9 wasn't saved$`)
	contains(t, ok(t, "trail", "1", "6"), "Step 6 of session 1")
	fails(t, "That step couldn't be saved.", "trail", "1", "4")
}

func TestTrailShowsTheSizeLimit(t *testing.T) {
	dir := trailFixture(t)
	id := reserveApp(t, trailEmulator, "large")
	ok(t, id, "see")
	if err := os.WriteFile(filepath.Join(dir, "huge"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ok(t, id, "back")
	// done doesn't wait long for a step this large to be saved.
	for deadline := time.Now().Add(30 * time.Second); strings.HasSuffix(ok(t, "trail"), "running\n") && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	ok(t, id, "see")
	ok(t, id, "done")
	matches(t, ok(t, "trail"), `3 steps  done, not saved from step 2 on: its file reached the 50 MB limit$`)
	text := ok(t, "trail", "1")
	contains(t, text, "Nothing was saved from step 2 on: its file reached the 50 MB limit\n")
	lacks(t, text, "MISSING")
	fails(t, "Nothing was saved from step 2 on", "trail", "1", "3")
}

func TestTrailOffAndOn(t *testing.T) {
	dir := trailFixture(t)
	folder := filepath.Join(dir, "trail")
	if got := ok(t, "trail"); got != "No sessions are saved.\n" {
		t.Fatalf("got %q", got)
	}
	id := reserveApp(t, trailEmulator, "first")
	ok(t, id, "see")
	awaitSteps(t, folder, 1)
	contains(t, ok(t, "trail", "off"), "The trail is off.", "3 days old, in "+folder)
	ok(t, id, "see")
	ok(t, id, "done")
	second := reserveApp(t, trailEmulator, "second")
	ok(t, second, "see")
	ok(t, second, "done")
	list := ok(t, "trail")
	matches(t, list, `^1 .* done, not saved from step 2 on: the trail was turned off$`)
	contains(t, list, "The trail is off, so new sessions aren't saved. To turn it on: device trail on\n")
	lacks(t, list, "second")
	contains(t, ok(t, "trail", "on"), "The trail is on.", folder)
	third := reserveApp(t, trailEmulator, "third")
	ok(t, third, "see")
	ok(t, third, "done")
	matches(t, ok(t, "trail"), `^2 .*"third".*\n1 .*"first"`)
}

func awaitSteps(t *testing.T, folder string, steps int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if list, _ := trail.Sessions(folder); len(list) > 0 && list[0].Steps == steps {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the step wasn't saved")
		}
	}
}

func TestTrailShowsRunningAndKilledSessions(t *testing.T) {
	dir := trailFixture(t)
	id := reserveApp(t, trailEmulator, "me")
	ok(t, id, "see")
	awaitSteps(t, filepath.Join(dir, "trail"), 1)
	matches(t, ok(t, "trail"), `  1 step  running$`)
	matches(t, ok(t, "trail", "1"), `^  1 .* see `)
	data, err := os.ReadFile(filepath.Join(dir, "runner-pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !strings.HasSuffix(ok(t, "trail"), "  1 step  stopped\n"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("got %s", ok(t, "trail"))
		}
	}
	matches(t, ok(t, "trail", "1"), `^  1 .* see `)
}

func TestTrailListsTheNewestAndSkipsAnUnreadableFile(t *testing.T) {
	folder := filepath.Join(trailFixture(t), "trail")
	const made = 23
	for range made {
		trail.Start(folder, trail.Session{Device: trailEmulator, Owner: "me"}, trail.Target{}, io.Discard).Close("expired")
	}
	if err := os.WriteFile(filepath.Join(folder, "22.jsonl"), []byte("not a trail\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(ok(t, "trail")), "\n")
	if len(lines) != listedSessions+1 || !strings.HasPrefix(lines[0], "23 ") || !strings.HasPrefix(lines[1], "21 ") || !strings.HasPrefix(lines[listedSessions], "2 more, older.") {
		t.Fatalf("got %s", strings.Join(lines, "\n"))
	}
	if got := strings.Count(ok(t, "trail", "--json"), `"number":`); got != made-1 {
		t.Fatalf("--json lists %d sessions", got)
	}
	fails(t, "unreadable file", "trail", "22")
}

func TestTrailForOnePhone(t *testing.T) {
	folder := filepath.Join(trailFixture(t), "trail")
	settings := func() string {
		data, _ := os.ReadFile(filepath.Join(folder, "settings.json"))
		return string(data)
	}
	// None of these may change anything, least of all every device.
	for target, want := range map[string]string{
		"android:" + mutePhone: "couldn't be read",
		"android:NOTTHERE":     "adb doesn't see",
		"android:":             "android:<serial>",
		"android":              "android:<serial>",
		usbPhone:               "android:<serial>",
		"":                     "usage:",
		" ":                    "usage:",
		trailEmulator:          "follow device trail on",
		"ios:ABC":              "follow device trail on",
		"ios":                  "follow device trail on",
	} {
		for _, way := range []string{"on", "off"} {
			fails(t, want, "trail", way, target)
		}
	}
	if settings() != "" {
		t.Fatalf("the settings changed: %s", settings())
	}
	// The same phone over USB and over Wi-Fi.
	for _, pair := range [][2]string{{usbPhone, wifiPhone}, {wifiPhone, usbPhone}} {
		contains(t, ok(t, "trail", "on", "android:"+pair[0]), "The trail is on for android:"+pair[0])
		if settings() != `{"phones":["`+usbPhone+`"]}` {
			t.Fatalf("got %s", settings())
		}
		contains(t, ok(t, "trail", "off", "android:"+pair[1]), "The trail is off for android:"+pair[1])
		if settings() != `{}` {
			t.Fatalf("got %s", settings())
		}
	}
	ok(t, "trail", "off")
	contains(t, ok(t, "trail", "on", "android:"+usbPhone), "still off for every device")
	contains(t, ok(t, "trail", "on", "android:"+usbPhone, "--json"), `"all_off":true`)
	ok(t, "trail", "on")
	id := reserveApp(t, "android:"+wifiPhone, "phone")
	ok(t, id, "see")
	ok(t, id, "done")
	matches(t, ok(t, "trail"), `^1  android:192\.168\.88\.7:40395  "phone"`)
}

func TestParseTrail(t *testing.T) {
	for line, want := range map[string]command{
		"trail":                   {verb: "trail"},
		"trail 3":                 {verb: "trail", saved: 3},
		"trail 3 4 --json":        {verb: "trail", saved: 3, step: 4, json: true},
		"trail on":                {verb: "trail on"},
		"trail off android:1.2:3": {verb: "trail off", target: "android:1.2:3"},
	} {
		if got, err := parse(strings.Fields(line)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, %v", line, got, err)
		}
	}
	for _, line := range []string{"trail 0", "trail -1", "trail x", "trail 1 x", "trail 1 2 3", "trail on a b", "trail see", "trail 1 --as me", "trail --frames"} {
		if _, err := parse(strings.Fields(line)); err == nil || err.Error() != trailUsage {
			t.Errorf("%s: got %v", line, err)
		}
	}
	if session.IsID(trail.Name) {
		t.Error("a session id could be the word trail")
	}
	// After a session's id the word is still no command.
	if _, err := parse([]string{"abcd2345", "trail"}); err == nil || err.Error() != usage {
		t.Errorf("got %v", err)
	}
}

func TestTrailChanges(t *testing.T) {
	element := func(ref, value string, leftOut bool) trail.Element {
		return trail.Element{Element: protocol.Element{Ref: ref, Role: "text-field", Label: ref, Value: value}, LeftOut: leftOut}
	}
	screen := func(keyboard bool, elements ...trail.Element) trail.Screen {
		return trail.Screen{Keyboard: keyboard, Elements: elements}
	}
	plain := screen(false, element("e1", "a", false))
	for name, test := range map[string]struct {
		printed, after trail.Screen
		moved          bool
		want           string
	}{
		"same":            {plain, plain, false, "no change"},
		"moved":           {plain, plain, true, "  moved, 1 unchanged\n"},
		"value":           {plain, screen(false, element("e1", "b", false)), false, "~ e1  text-field  \"e1\"  = \"a\" → \"b\"\n  0 unchanged\n"},
		"left out since":  {plain, screen(false, element("e1", "", true)), false, "no change, not counting a value that was left out"},
		"keyboard up":     {plain, screen(true, plain.Elements...), false, "+ the keyboard\n  1 unchanged"},
		"keys":            {screen(true, plain.Elements...), screen(true, plain.Elements...), false, "no change, not counting the keyboard's keys"},
		"added, left out": {plain, screen(false, append(slices.Clone(plain.Elements), element("e2", "", true))...), false, "+ e2  text-field  \"e2\"  (text left out)\n  1 unchanged\n"},
		"gone":            {plain, screen(false), false, "- e1  text-field  \"e1\"  = \"a\"\n  0 unchanged\n"},
	} {
		if got := changesText(test.printed, test.after, test.moved); got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
}

func TestTrailCommandText(t *testing.T) {
	value := "₹5 0"
	for want, step := range map[string]trail.Step{
		"tap e1 --expect 'Airplane mode' --frames --trace /t.pftrace": {Op: "tap", Ref: "e1", Expect: "Airplane mode", Frames: true, Trace: "/t.pftrace"},
		"tap <a label that wasn't found>":                             {Op: "tap", FlowLine: 3},
		"back":                                                        {Op: "back", FlowLine: 4},
		"tap <a keyboard key>":                                        {Op: "tap", Keyboard: true},
		"swipe down e2":                                               {Op: "swipe", Direction: "down", Ref: "e2"},
		"set appearance dark":                                         {Op: "set", Setting: "appearance", Value: "dark"},
		"wait <left out>":                                             {Op: "wait", Timeout: "10s"},
		`wait 'Don'\''t allow'`:                                       {Op: "wait", Label: "Don't allow"},
		"wait 'Loading data' --contains --gone --timeout 3":           {Op: "wait", Label: "Loading data", Contains: true, Gone: true, Timeout: "3s"},
		"wait Total --value '₹5 0'":                                   {Op: "wait", Label: "Total", HasValue: &value},
		"wait Total --value <left out>":                               {Op: "wait", Label: "Total", HasValue: new(string)},
		"record stop /v.mp4":                                          {Op: "record-stop", Path: "/v.mp4"},
		`relaunch "a\x1b\nb"`:                                         {Op: "relaunch", App: "a\x1b\nb"},
	} {
		if got := commandText(step); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestTrailDoesNotSayTypedWhenNothingWas(t *testing.T) {
	length := 3
	for code, want := range map[string]string{"": "typed 3 characters", protocol.NotTyped: "3 characters to type"} {
		step := trail.Step{Op: "type", Sent: true, Code: code, Characters: &length}
		if text := strings.Join(resultLines(trail.Record{}, step), "\n"); !strings.Contains(text, want) {
			t.Errorf("with code %q got %q", code, text)
		}
	}
}
