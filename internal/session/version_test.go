package session

import (
	"net"
	"net/http"
	"os"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestRunnerFromAnotherVersion(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "nd-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("NIDUS_DEVICE_STATE_DIR", dir)
	device := "android:emulator-5554"
	sock, _, err := paths(device)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	// An older runner: it answers see and doesn't know the fields of anything newer.
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		request, err := protocol.DecodeRequest(q.Body)
		if err != nil || request.Op != "see" {
			writeJSON(w, http.StatusBadRequest, failed("invalid_request", "invalid JSON request"))
			return
		}
		writeJSON(w, http.StatusOK, protocol.Response{})
	})}
	go server.Serve(listener)
	defer server.Close()

	for _, test := range []struct {
		name, runner string
		request      protocol.Request
		code         string
	}{
		{"old runner, known request", "0.0.1", protocol.Request{Op: "see"}, ""},
		{"old runner, unknown request", "0.0.1", protocol.Request{Op: "back"}, "session_outdated"},
		{"old runner, stop", "0.9.1", protocol.Request{Op: "stop"}, "session_outdated"},
		{"old runner, set", "0.10.0", protocol.Request{Op: "set", Setting: protocol.Appearance, Value: "dark"}, "session_outdated"},
		{"old runner, wait for a value", "0.18.2", protocol.Request{Op: "wait", Label: "Total", HasValue: "5", Timeout: protocol.DefaultWait}, "session_outdated"},
		{"old runner, run", "0.21.0", protocol.Request{Op: "run", Steps: []protocol.FlowStep{{Line: 1, Request: protocol.Request{Op: "back"}}}}, "session_outdated"},
		{"old runner, tap in a flow with part of a label", "0.22.0", protocol.Request{Op: "run", Steps: []protocol.FlowStep{{Line: 1, Request: protocol.Request{Op: "tap", Label: "Krrish", Contains: true}}}}, "session_outdated"},
		{"old runner, type in a flow by the text beside the field", "0.24.0", protocol.Request{Op: "run", Steps: []protocol.FlowStep{{Line: 1, Request: protocol.Request{Op: "type", Label: "0", Text: "250", Beside: "Vikram"}}}}, "session_outdated"},
		{"old runner, relaunch with a link", "0.23.0", protocol.Request{Op: "relaunch", App: "app://x", Link: true}, "session_outdated"},
		{"old runner, relaunch with a link in a flow", "0.23.0", protocol.Request{Op: "run", Steps: []protocol.FlowStep{{Line: 1, Request: protocol.Request{Op: "relaunch", App: "app://x", Link: true}}}}, "session_outdated"},
		{"runner from before versions", "", protocol.Request{Op: "back"}, "session_outdated"},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := "abcd2345"
			if err := writeRecord(id, record{Device: device, Token: "t", Version: test.runner}); err != nil {
				t.Fatal(err)
			}
			if _, err := Call(id, test.request); codeOf(err) != test.code || (test.code == "" && err != nil) {
				t.Fatalf("error = %v, want code %q", err, test.code)
			}
		})
	}
}
