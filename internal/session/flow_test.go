package session

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

func flowOf(requests ...protocol.Request) protocol.Request {
	flow := protocol.Request{Op: "run"}
	for index, request := range requests {
		flow.Steps = append(flow.Steps, protocol.FlowStep{Line: 10 + index, Request: request})
	}
	return flow
}

func TestEachStepOfAFlowIsSavedWithoutSecrets(t *testing.T) {
	dir := trailFixture(t)
	id := reserveTrail(t, queueDevice)
	response := act(t, id, flowOf(
		protocol.Request{Op: "open", App: "test://host/path?token=" + secretMark},
		protocol.Request{Op: "relaunch", App: "test://host/path?token=" + secretMark, Link: true},
		protocol.Request{Op: "tap", Label: "Home"},
		protocol.Request{Op: "type", Label: "Name", Text: secretMark},
		protocol.Request{Op: "tap", Label: "Missing " + secretMark},
	))
	if response.Failure == nil || len(response.Flow.Steps) != 5 {
		t.Fatalf("%+v", response)
	}
	finish(t, id)
	record := saved(t, dir, 1)[0]
	var ops []string
	for index, step := range record.Saved {
		ops = append(ops, step.Op)
		if step.FlowLine != 10+index {
			t.Errorf("%s has line %d", step.Op, step.FlowLine)
		}
	}
	if !slices.Equal(ops, []string{"open", "relaunch", "tap", "type", "tap"}) {
		t.Fatalf("saved %q", ops)
	}
	tapped, typed := record.Saved[2], record.Saved[3]
	if tapped.Element == nil || tapped.Element.Label != "Home" || !tapped.Sent || len(tapped.Points) != 1 {
		t.Errorf("%+v", tapped)
	}
	if typed.Characters == nil || *typed.Characters != len(secretMark) {
		t.Errorf("%+v", typed)
	}
	data, err := os.ReadFile(filepath.Join(dir, "1.jsonl"))
	if err != nil || strings.Contains(string(data), secretMark) {
		t.Errorf("a secret was saved: %v\n%s", err, data)
	}
}

// slowApp counts the actions it gets, each of which takes a while.
func slowApp(actions, finished *atomic.Int32, took time.Duration) fakeBackend {
	return fakeBackend{call: func(_ context.Context, command protocol.Command) (protocol.Result, error) {
		if command.Op != "snapshot" {
			actions.Add(1)
			time.Sleep(took)
			finished.Add(1)
		}
		return fakeSnapshot("Open"), nil
	}}
}

func serveFlow(t *testing.T, backend protocol.Backend) (sock string, r *runner, served chan error) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "nd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock = filepath.Join(dir, "s")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	r = &runner{view: Status{Op: opReady}, token: "t", executor: protocol.Executor{Backend: backend}, release: make(chan struct{})}
	served = make(chan error, 1)
	go func() { served <- r.serve(context.Background(), listener, filepath.Join(dir, "owner")) }()
	return sock, r, served
}

func TestAFlowEndsBeforeItsNextStep(t *testing.T) {
	back := protocol.Request{Op: "back"}
	body, _ := json.Marshal(flowOf(back, back, back, back))
	for name, end := range map[string]func(cancel context.CancelFunc, r *runner){
		"when its client dies": func(cancel context.CancelFunc, _ *runner) { cancel() },
		"on done":              func(_ context.CancelFunc, r *runner) { r.beginRelease(endedDone) },
	} {
		t.Run(name, func(t *testing.T) {
			var actions, finished atomic.Int32
			sock, r, served := serveFlow(t, slowApp(&actions, &finished, 400*time.Millisecond))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", sock) }}}
			request, _ := http.NewRequestWithContext(ctx, "POST", "http://unix/call", strings.NewReader(string(body)))
			request.Header.Set("Authorization", "Bearer t")
			go client.Do(request)
			for actions.Load() == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			end(cancel, r)
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				r.viewMu.Lock()
				busy := r.view.Busy
				r.viewMu.Unlock()
				if !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the flow went on")
				}
			}
			if actions.Load() != 1 || finished.Load() != 1 {
				t.Errorf("%d actions were sent and %d finished", actions.Load(), finished.Load())
			}
			if name == "on done" {
				if err := <-served; err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestAFlowOutlivesTheLimitsOfASingleCall(t *testing.T) {
	var actions, finished atomic.Int32
	sock, _, _ := serveFlow(t, slowApp(&actions, &finished, 700*time.Millisecond))
	home := protocol.Request{Op: "home"}
	body, _ := json.Marshal(flowOf(home, home, home))
	started := time.Now()
	status, data, err := send(sock, "POST", "/call", "t", body, flowTimeout)
	var response protocol.Response
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &response) != nil || response.Flow == nil || len(response.Flow.Steps) != 3 {
		t.Fatalf("%d, %s, %v", status, data, err)
	}
	if took := time.Since(started); took < readTimeout+time.Second {
		t.Fatalf("the flow took only %s, so this shows nothing", took)
	}
}

func TestFlowTimeoutCoversTheLastStep(t *testing.T) {
	if flowTimeout < protocol.MaxFlowLength+protocol.OpenTimeout+20*time.Second {
		t.Error("a flow could still be running when its caller gives up")
	}
}
