package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

func TestSplitWords(t *testing.T) {
	for line, want := range map[string][]string{
		`tap "Add expense"`:        {"tap", "Add expense"},
		`type 'It''s' "a \"b\" c"`: {"type", "Its", `a "b" c`},
		`type Name ""`:             {"type", "Name", ""},
		`tap Add\ expense`:         {"tap", "Add expense"},
		`tap 'a\b' "a\b"`:          {"tap", `a\b`, `a\b`},
		"wait\t₹570.00   --gone":   {"wait", "₹570.00", "--gone"},
		`tap $HOME;ls|x`:           {"tap", "$HOME;ls|x"},
	} {
		if got, err := splitWords(line); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q, %v", line, got, err)
		}
	}
	for _, line := range []string{`tap "Add`, `tap 'Add`, `tap Add\`} {
		if _, err := splitWords(line); err == nil {
			t.Errorf("%s was accepted", line)
		}
	}
}

func TestParseFlow(t *testing.T) {
	steps, err := parseFlow("\ufeff# A check\r\nrelaunch app://x\r\n\r\n  tap \"Add expense\" --expect Total\r\ntaps 4 5 Delete:x2 --gap 50ms\r\ntype Name \"a # b\"\r\nwait 570 --contains --timeout 20\r\nshot out.png\r\nshot\r\nshot\r\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path, _ := filepath.Abs("out.png")
	want := []protocol.FlowStep{
		{Line: 2, Request: protocol.Request{Op: "relaunch", App: "app://x", Link: true}},
		{Line: 4, Request: protocol.Request{Op: "tap", Label: "Add expense", Expect: "Total"}},
		{Line: 5, Request: protocol.Request{Op: "taps", Targets: []string{"4", "5", "Delete:x2"}, Gap: 50 * time.Millisecond}},
		{Line: 6, Request: protocol.Request{Op: "type", Label: "Name", Text: "a # b"}},
		{Line: 7, Request: protocol.Request{Op: "wait", Label: "570", Contains: true, Timeout: 20 * time.Second}},
		{Line: 8, Request: protocol.Request{Op: "shot", Path: path}},
	}
	if !reflect.DeepEqual(steps[:6], want) {
		t.Errorf("got %+v", steps[:6])
	}
	if steps[6].Request.Path == steps[7].Request.Path {
		t.Error("two shots without a path would overwrite each other")
	}
}

func TestEveryMistakeInAFlowIsReported(t *testing.T) {
	flow := strings.Join([]string{
		"tap Save", "tpye Password hunter2", `type "Password" "hunter2`, "type Password hunter2 hunter2",
		"tap e12", "taps 4 e3:x2", "tap Save --frames", "record start", "run other.flow", "logs", "swipe left e4",
		"device 1234 tap Save", "wait Total --timeout 99", "set appearance blue", "tap Save --json", "type Password --hunter2", "see",
	}, "\n")
	_, err := parseFlow(flow, time.Now())
	if err == nil {
		t.Fatal("the flow was accepted")
	}
	message := err.Error()
	for _, want := range []string{"line 2: a flow takes only", "line 3: a \" quote", "line 4: write it as type <label> <text>", "line 5: in a flow tap takes labels", "line 6:", "line 7: --frames", "line 8:", "line 9:", "line 10:", "line 11: in a flow swipe", "line 12: leave out device", "line 13: --timeout", "line 14: set appearance", "line 15:", "line 16: unknown flag", "line 17:", "Nothing was sent."} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
	if strings.Contains(message, "hunter2") || strings.Contains(message, "line 1:") {
		t.Error(message)
	}
}

func TestContainsInAFlow(t *testing.T) {
	steps, err := parseFlow("tap Krrish --contains\nhold --contains \"pays you\"\ntap Krrish --contains --expect Total", time.Now())
	want := []protocol.FlowStep{
		{Line: 1, Request: protocol.Request{Op: "tap", Label: "Krrish", Contains: true}},
		{Line: 2, Request: protocol.Request{Op: "hold", Label: "pays you", Contains: true}},
		{Line: 3, Request: protocol.Request{Op: "tap", Label: "Krrish", Contains: true, Expect: "Total"}},
	}
	if err != nil || !reflect.DeepEqual(steps, want) {
		t.Errorf("%+v, %v", steps, err)
	}
	_, err = parseFlow("tap Save\ntype Name hunter2 --contains\ntaps 4 5 --contains\nback --contains\ntap --contains\ntap e5 --contains\ntap Krrish --contains --gone", time.Now())
	if err == nil {
		t.Fatal("the flow was accepted")
	}
	message := err.Error()
	for _, want := range []string{"line 2: --contains is only supported for wait, and for tap and hold in a flow", "line 3: --contains is only", "line 4: --contains is only", "line 5: write it as tap <label> [--contains]", "line 6: in a flow tap takes labels", "line 7: --gone is only supported for wait."} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
	if strings.Contains(message, "hunter2") || strings.Contains(message, "line 1:") {
		t.Error(message)
	}
}

func TestBesideInAFlow(t *testing.T) {
	steps, err := parseFlow("tap 0 --beside Vikram\ntype \"0\" \"250\" --beside \"Vikram Rao\"\nhold --beside=Vikram Krrish --contains\ntype 0 --beside Vikram -- --250\ntap 0 --beside Vikram --expect Total", time.Now())
	want := []protocol.FlowStep{
		{Line: 1, Request: protocol.Request{Op: "tap", Label: "0", Beside: "Vikram"}},
		{Line: 2, Request: protocol.Request{Op: "type", Label: "0", Text: "250", Beside: "Vikram Rao"}},
		{Line: 3, Request: protocol.Request{Op: "hold", Label: "Krrish", Contains: true, Beside: "Vikram"}},
		{Line: 4, Request: protocol.Request{Op: "type", Label: "0", Text: "--250", Beside: "Vikram"}},
		{Line: 5, Request: protocol.Request{Op: "tap", Label: "0", Beside: "Vikram", Expect: "Total"}},
	}
	if err != nil || !reflect.DeepEqual(steps, want) {
		t.Errorf("%+v, %v", steps, err)
	}
	_, err = parseFlow("tap Save\ntaps 4 5 --beside hunter2\nwait Total --beside hunter2\nback --beside hunter2\ntap 0 --beside\ntap 0 --beside ''\ntype 0 --beside hunter2\ntype 0 hunter2 --contains --beside hunter2\ntap e5 --beside hunter2\ntap 0 --beside hunter2 --beside hunter2", time.Now())
	if err == nil {
		t.Fatal("the flow was accepted")
	}
	message := err.Error()
	for _, want := range []string{"line 2: --beside is only supported for tap, hold and type in a flow", "line 3: --beside is only", "line 4: --beside is only", "line 5: --beside needs a value", "line 6: --beside needs a value", "line 7: write it as type <label> <text> [--beside <text>]", "line 8: --contains is only", "line 9: in a flow tap takes labels", "line 10: --beside takes one text"} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in:\n%s", want, message)
		}
	}
	if strings.Contains(message, "hunter2") || strings.Contains(message, "line 1:") {
		t.Error(message)
	}
}

func TestFlowLimits(t *testing.T) {
	if _, err := parseFlow(strings.Repeat("back\n", protocol.MaxFlowSteps), time.Now()); err != nil {
		t.Error(err)
	}
	for _, flow := range []string{"", "# nothing\n", strings.Repeat("back\n", protocol.MaxFlowSteps+1)} {
		if _, err := parseFlow(flow, time.Now()); err == nil {
			t.Errorf("a flow of %d bytes was accepted", len(flow))
		}
	}
	if _, err := readFlow("-", strings.NewReader(strings.Repeat("#", maxFlowBytes+1)), time.Now()); err == nil {
		t.Error("a flow that is too large was accepted")
	}
}

func TestStepTextHidesWhatIsPrivate(t *testing.T) {
	for text, request := range map[string]protocol.Request{
		`type "Card number" …`:           {Op: "type", Label: "Card number", Text: "4242"},
		`open app://x…`:                  {Op: "open", App: "app://x?token=4242"},
		`relaunch app://x…`:              {Op: "relaunch", App: "app://x?token=4242", Link: true},
		`wait Total --contains`:          {Op: "wait", Label: "Total", Contains: true},
		`tap Krrish --contains`:          {Op: "tap", Label: "Krrish", Contains: true},
		`type 0 … --beside "Vikram Rao"`: {Op: "type", Label: "0", Text: "4242", Beside: "Vikram Rao"},
		`set appearance dark`:            {Op: "set", Setting: "appearance", Value: "dark"},
		`tap Save --expect "Saved here"`: {Op: "tap", Label: "Save", Expect: "Saved here"},
	} {
		if got := flowStepText(request); got != text {
			t.Errorf("got %s, want %s", got, text)
		}
	}
}

func TestFailedFlowNamesTheLine(t *testing.T) {
	steps := []protocol.FlowStep{{Line: 3, Request: protocol.Request{Op: "back"}}, {Line: 7, Request: protocol.Request{Op: "type", Label: "Name", Text: "hunter2"}}}
	response := protocol.Response{Failure: &protocol.Failure{Code: "not_sent", Message: "it is covered."}}
	response.Flow = &protocol.Flow{Steps: []protocol.FlowResult{{Line: 3, Milliseconds: 1200}, {Line: 7, Failed: true}}, Milliseconds: 1500}
	finishFlow(&response, steps)
	if got := response.Failure.Message; got != "line 7, type Name …: it is covered." {
		t.Error(got)
	}
	if got := flowLines(response.Flow); got != "  1.2s  line 3  back\n1 step done in 1.5s\n" {
		t.Errorf("%q", got)
	}
}
