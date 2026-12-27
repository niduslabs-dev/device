package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

func TestParse(t *testing.T) {
	for _, test := range []struct {
		args    string
		verb    string
		request protocol.Request
	}{
		{args: "", verb: "list"},
		{args: "--json", verb: "list"},
		{args: "--version", verb: "version"},
		{args: "update", verb: "update"},
		{args: "update 0.1.0", verb: "update"},
		{args: "use ios --as QA", verb: "use"},
		{args: "use --as=QA android", verb: "use"},
		{args: "abcd2345 open com.android.settings", verb: "open", request: protocol.Request{Op: "open", App: "com.android.settings"}},
		{args: "abcd2345 tap e3 --expect Account", verb: "tap", request: protocol.Request{Op: "tap", Ref: "e3", Expect: "Account"}},
		{args: "abcd2345 tap e3 --frames", verb: "tap", request: protocol.Request{Op: "tap", Ref: "e3", Frames: true}},
		{args: "abcd2345 tap e3 --trace t.pftrace", verb: "tap", request: protocol.Request{Op: "tap", Ref: "e3", Trace: "t.pftrace"}},
		{args: "abcd2345 taps 4 5 0 + 1 2 0", verb: "taps", request: protocol.Request{Op: "taps", Targets: []string{"4", "5", "0", "+", "1", "2", "0"}, Gap: protocol.DefaultGap}},
		{args: "abcd2345 taps e3:x5 --gap 50ms Delete:800ms --expect Total", verb: "taps", request: protocol.Request{Op: "taps", Targets: []string{"e3:x5", "Delete:800ms"}, Gap: 50 * time.Millisecond, Expect: "Total"}},
		{args: "abcd2345 taps - -- --", verb: "taps", request: protocol.Request{Op: "taps", Targets: []string{"-", "--"}, Gap: protocol.DefaultGap}},
		{args: "abcd2345 type e3 -5", verb: "type", request: protocol.Request{Op: "type", Ref: "e3", Text: "-5"}},
		{args: "abcd2345 type e3 -- --json", verb: "type", request: protocol.Request{Op: "type", Ref: "e3", Text: "--json"}},
		{args: "abcd2345 scroll down --json", verb: "scroll", request: protocol.Request{Op: "scroll", Direction: "down"}},
		{args: "abcd2345 swipe down", verb: "swipe", request: protocol.Request{Op: "swipe", Direction: "down"}},
		{args: "abcd2345 swipe up e3", verb: "swipe", request: protocol.Request{Op: "swipe", Direction: "up", Ref: "e3"}},
		{args: "abcd2345 set text-size large", verb: "set", request: protocol.Request{Op: "set", Setting: "text-size", Value: "large"}},
		{args: "abcd2345 relaunch", verb: "relaunch", request: protocol.Request{Op: "relaunch"}},
		{args: "abcd2345 relaunch com.example.app", verb: "relaunch", request: protocol.Request{Op: "relaunch", App: "com.example.app"}},
		{args: "abcd2345 relaunch app://x?a=1", verb: "relaunch", request: protocol.Request{Op: "relaunch", App: "app://x?a=1", Link: true}},
		{args: "abcd2345 stop", verb: "stop", request: protocol.Request{Op: "stop"}},
		{args: "abcd2345 stop com.example.app", verb: "stop", request: protocol.Request{Op: "stop", App: "com.example.app"}},
		{args: "abcd2345 shot", verb: "shot", request: protocol.Request{Op: "shot"}},
		{args: "abcd2345 home", verb: "home", request: protocol.Request{Op: "home"}},
		{args: "abcd2345 done", verb: "done", request: protocol.Request{Op: "done"}},
	} {
		parsed, err := parse(strings.Fields(test.args))
		if err != nil || parsed.verb != test.verb || !reflect.DeepEqual(parsed.request, test.request) {
			t.Errorf("%q: %+v, %v", test.args, parsed, err)
		}
	}
	for _, args := range []string{"use ios", "abcd2345", "abcd2345 tap", "abcd2345 back --expect X", "abcd2345 home now", "abcd2345 stop a b", "abcd2345 set appearance", "abcd2345 serve", "update 0.1.0 0.2.0", "update --json", "abcd2345 tap e1 --expect", "abcd2345 hold e1 --frames", "--frames", "abcd2345 tap e1 --trace", "abcd2345 see --trace t", "use ios --as QA --trace t", "use ios --as QA --frames", "use ios --keep 30m", "use ios --as QA --keep", "--keep 30m", "--wait 5m", "use ios --wait 5m", "use ios --as QA --wait", "update --wait 5m", "abcd2345 see --wait 5m", "update --keep 30m", "abcd2345 see --keep 30m", "abcd2345 type e1 --hunter2", "abcd2345 taps", "abcd2345 taps 4 --gap 100", "abcd2345 taps 4 --gap 301ms", "abcd2345 taps 4 --gap", "abcd2345 taps 4:x51", "abcd2345 taps 4 --frames", "abcd2345 tap e1 --gap 50ms", "--gap 50ms", "use taps --as QA --gap 50ms", "update --gap 50ms", "trail --gap 50ms"} {
		_, err := parse(strings.Fields(args))
		if err == nil {
			t.Errorf("%q was accepted", args)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: the error repeats typed text", args)
		}
	}
}

func TestParseKeep(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"30m": 30 * time.Minute, "10m1s": 10*time.Minute + time.Second, "1h": time.Hour, "60m": time.Hour, "0.5h": 30 * time.Minute,
	} {
		parsed, err := parse([]string{"use", "ios", "--as", "QA", "--keep", value})
		if err != nil || parsed.verb != "use" || parsed.keep != want {
			t.Errorf("%s: %+v, %v", value, parsed, err)
		}
	}
	for _, value := range []string{"10m", "5m", "0", "-30m", "1h1s", "2h", "30", "half an hour"} {
		_, err := parse([]string{"use", "ios", "--as", "QA", "--keep=" + value})
		if err == nil || !strings.Contains(err.Error(), "over 10m and up to 1h") {
			t.Errorf("%s: %v", value, err)
		}
	}
}

func TestParseUseWait(t *testing.T) {
	for value, want := range map[string]time.Duration{"1s": time.Second, "10m": 10 * time.Minute, "1h": time.Hour} {
		parsed, err := parse([]string{"use", "ios", "--as", "QA", "--keep", "30m", "--json", "--wait", value})
		if err != nil || parsed.wait != want || parsed.keep != 30*time.Minute || !parsed.json {
			t.Errorf("%s: %+v, %v", value, parsed, err)
		}
	}
	for _, value := range []string{"0", "0s", "-1m", "1h1s", "10", "a while"} {
		_, err := parse([]string{"use", "ios", "--as", "QA", "--wait=" + value})
		if err == nil || !strings.Contains(err.Error(), "over 0 and up to 1h") {
			t.Errorf("%s: %v", value, err)
		}
	}
}

func TestPrintResponse(t *testing.T) {
	var stdout, stderr bytes.Buffer
	printResponse(protocol.Response{
		Result: protocol.Result{Elements: []protocol.Element{
			{Ref: "e3", Role: "button", Label: "Account"},
			{Ref: "e4", Role: "search-field", Label: "Search", Value: "wifi"},
			{Ref: "e5", Role: "switch", ID: "wifi_toggle"},
		}},
		Failure: &protocol.Failure{Code: "expect_not_seen", Message: "not seen"},
	}, &stdout, &stderr)
	want := "e3  button  \"Account\"\ne4  search-field  \"Search\"  = \"wifi\"\ne5  switch  #wifi_toggle\n"
	if stdout.String() != want || stderr.String() != "not seen\n" {
		t.Fatalf("got\n%s\nand %q", stdout.String(), stderr.String())
	}
}

func TestParseWait(t *testing.T) {
	parsed, err := parse([]string{"abc", "wait", "Friends"})
	if err != nil || parsed.request.Label != "Friends" || parsed.request.Timeout != protocol.DefaultWait {
		t.Fatalf("%+v, %v", parsed, err)
	}
	parsed, err = parse([]string{"abc", "wait", "Friends", "--timeout", "2.5"})
	if err != nil || parsed.request.Timeout != 2500*time.Millisecond {
		t.Fatalf("%+v, %v", parsed, err)
	}
	for _, args := range [][]string{
		{"abc", "wait"},
		{"abc", "wait", "Friends", "--timeout", "0"},
		{"abc", "wait", "Friends", "--timeout", "soon"},
		{"abc", "wait", "Friends", "--timeout", "3600"},
		{"abc", "see", "--timeout", "3"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatalf("%q was accepted", args)
		}
	}
}

func TestParseWaitChecks(t *testing.T) {
	for _, test := range []struct {
		args []string
		want protocol.Check
	}{
		{[]string{"Loading", "--gone"}, protocol.Check{Label: "Loading", Gone: true}},
		{[]string{"--contains", "570"}, protocol.Check{Label: "570", Contains: true}},
		{[]string{"570", "--gone", "--contains", "--timeout", "3"}, protocol.Check{Label: "570", Gone: true, Contains: true}},
		{[]string{"Total", "--value", "₹570"}, protocol.Check{Label: "Total", Value: "₹570"}},
		{[]string{"Total", "--value=--5"}, protocol.Check{Label: "Total", Value: "--5"}},
		{[]string{"e12"}, protocol.Check{Label: "e12"}},
	} {
		parsed, err := parse(append([]string{"abc", "wait"}, test.args...))
		if err != nil || parsed.request.Check() != test.want {
			t.Errorf("%q: %+v, %v", test.args, parsed.request, err)
		}
	}
	for want, args := range map[string][]string{
		"--value can't be combined":                  {"abc", "wait", "Total", "--value", "5", "--gone"},
		"--value can't be combined with --gone":      {"abc", "wait", "Total", "--contains", "--value", "5"},
		"--value needs a value":                      {"abc", "wait", "Total", "--value"},
		"--value needs":                              {"abc", "wait", "Total", "--value", ""},
		"wait requires a label":                      {"abc", "wait", " ", "--gone"},
		"usage: device <id> wait <label> [--gone]":   {"abc", "wait", "--gone"},
		"--gone is only supported for wait. Put --":  {"abc", "type", "e1", "--gone"},
		"--value is only supported for wait":         {"abc", "tap", "e1", "--value", "secret"},
		"--contains is only supported":               {"--contains"},
		"only in a flow: device <id> run <file>":     {"abc", "tap", "Krrish", "--contains"},
		"type takes a ref here. --beside works only": {"abc", "type", "e5", "secret", "--beside", "secret"},
		"--beside is only supported for tap, hold":   {"abc", "see", "--beside", "secret"},
		"--beside is only supported for tap":         {"use", "ios", "--as", "x", "--beside", "secret"},
		"hold takes a ref here":                      {"abc", "hold", "e5", "--contains"},
		"and for tap and hold in a flow":             {"abc", "taps", "4", "--contains"},
		"--gone is only supported":                   {"update", "wait", "--gone"},
		"--gone is only supported for wait":          {"use", "wait", "--gone", "--as", "x"},
	} {
		if _, err := parse(args); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: %v, want %q", args, err, want)
		}
	}
	if parsed, err := parse([]string{"abc", "type", "e1", "--", "--gone"}); err != nil || parsed.request.Text != "--gone" {
		t.Errorf("%+v, %v", parsed, err)
	}
}

func TestIOSNeedsAMac(t *testing.T) {
	for _, target := range []string{"ios", "IOS:ABC"} {
		if err := checkHost("linux", target); err == nil || strings.Contains(err.Error(), "\n") {
			t.Fatalf("%s on linux: %v", target, err)
		}
		if err := checkHost("darwin", target); err != nil {
			t.Fatalf("%s on darwin: %v", target, err)
		}
	}
	for _, target := range []string{"android", "android:emulator-5554"} {
		if err := checkHost("linux", target); err != nil {
			t.Fatalf("%s on linux: %v", target, err)
		}
	}
}

func TestRecordStopPrintsOnlyThePathOnStdout(t *testing.T) {
	var stdout, stderr bytes.Buffer
	printResponse(protocol.Response{Result: protocol.Result{Path: "/v.mp4", Note: "It ended early."}}, &stdout, &stderr)
	if stdout.String() != "/v.mp4\n" || stderr.String() != "It ended early.\n" {
		t.Fatalf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

func TestUseSaysThatAPhoneIsSaved(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NIDUS_DEVICE_STATE_DIR", state)
	if err := os.MkdirAll(filepath.Join(state, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		record string
		asJSON bool
		stdout string
		lines  int
	}{
		{`{"device":"android:ABC"}`, false, "abcd2345\n", 0},
		{`{"device":"android:ABC","trail":true}`, false, "abcd2345\n", 1},
		{`{"device":"android:ABC","trail":true}`, true, `{"device":"android:ABC","id":"abcd2345"}` + "\n", 1},
	} {
		if err := os.WriteFile(filepath.Join(state, "sessions", "abcd2345.json"), []byte(test.record), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr strings.Builder
		if err := printReserved("abcd2345", "android:ABC", test.asJSON, &stdout, &stderr); err != nil {
			t.Fatal(err)
		}
		if stdout.String() != test.stdout || strings.Count(stderr.String(), "\n") != test.lines {
			t.Fatalf("%s: stdout %q, stderr %q", test.record, &stdout, &stderr)
		}
	}
}
