package ios

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

func TestTouchesFillTheirGaps(t *testing.T) {
	taps := []protocol.TapPoint{{X: 1, Y: 2}, {X: 3, Y: 4}, {X: 5, Y: 6, Hold: 800 * time.Millisecond}, {X: 7, Y: 8}}
	const frame = 1.0 / 60
	for gap, want := range map[time.Duration][]touch{
		100 * time.Millisecond: {{1, 2, 0, 0.09}, {3, 4, 0.1, 0.09}, {5, 6, 0.2, 0.8}, {7, 8, 1.1, 0.09}},
		// A gap that isn't whole frames is rounded up to them.
		60 * time.Millisecond: {{1, 2, 0, 4*frame - 0.01}, {3, 4, 4 * frame, 4*frame - 0.01}, {5, 6, 8 * frame, 0.8}, {7, 8, 12*frame + 0.8, 4*frame - 0.01}},
		30 * time.Millisecond: {{1, 2, 0, 2*frame - 0.01}, {3, 4, 2 * frame, 2*frame - 0.01}, {5, 6, 4 * frame, 0.8}, {7, 8, 6*frame + 0.8, 2*frame - 0.01}},
	} {
		got := touches(taps, gap)
		if len(got) != len(want) {
			t.Fatalf("got %+v", got)
		}
		for index := range got {
			if got[index].X != want[index].X || got[index].Y != want[index].Y ||
				math.Abs(got[index].At-want[index].At) > 1e-8 || math.Abs(got[index].Hold-want[index].Hold) > 1e-8 {
				t.Errorf("gap %s, touch %d: got %+v, want %+v", gap, index, got[index], want[index])
			}
			if index > 0 && got[index].At-got[index-1].At-got[index-1].Hold < liftMargin.Seconds()-1e-9 {
				t.Errorf("gap %s: touch %d starts before the one before it has lifted", gap, index)
			}
		}
	}
}

const touchLog = `{"timestamp":"2026-12-26 10:00:01.900000+0530","eventMessage":"presence: touching"}
{"timestamp":"2026-12-26 10:00:02.100000+0530","eventMessage":"presence: touching"}
{"timestamp":"2026-12-26 10:00:02.201500+0530","eventMessage":"presence: touching"}
{"count":3,"finished":1}
`

func TestParseTouchTimes(t *testing.T) {
	started := time.Date(2026, 12, 26, 4, 30, 2, 0, time.UTC)
	times := parseTouchTimes(touchLog, started)
	if len(times) != 2 || times[0] != 100*time.Millisecond || times[1] != 201500*time.Microsecond {
		t.Fatalf("got %v", times)
	}
	if times := parseTouchTimes(`{"timestamp":"yesterday","eventMessage":"presence: touching"}`, started); times != nil {
		t.Fatalf("a time in another form gave %v", times)
	}
}

func TestTouchTimesNeedOneForEachTap(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "log"), []byte(touchLog), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "xcrun"), []byte("#!/bin/sh\n/bin/cat '"+bin+"/log'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	lock, err := os.Create(filepath.Join(bin, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	backend := &iosBackend{device: "SIM", lock: lock}
	started := time.Date(2026, 12, 26, 4, 30, 2, 0, time.UTC)
	if times := backend.touchTimes(started, 2)(); len(times) != 2 {
		t.Fatalf("got %v", times)
	}
	if times := backend.touchTimes(started, 3)(); times != nil {
		t.Fatalf("a missing touch gave %v", times)
	}
	if backend.touchTimes(started, 1) != nil {
		t.Fatal("one tap has no gap to measure")
	}
}

func TestTapsOnTheHomeScreenAreRefused(t *testing.T) {
	backend, _ := mortalRunner(t, "taps", "")
	backend.home = true
	_, err := backend.Call(context.Background(), protocol.Command{Op: "taps", Taps: []protocol.TapPoint{{X: 1, Y: 1}}, Gap: protocol.DefaultGap})
	if err == nil || backend.gone() {
		t.Fatalf("got %v", err)
	}
}

// A child that keeps the output open must not hold up the answer.
func TestTouchTimesDoNotWaitForAChild(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "xcrun"), []byte("#!/bin/sh\n/bin/sleep 6 &\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	lock, err := os.Create(filepath.Join(bin, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	backend := &iosBackend{device: "SIM", lock: lock}
	started := time.Now()
	if times := backend.touchTimes(started, 2)(); times != nil {
		t.Fatalf("got %v", times)
	}
	if took := time.Since(started); took > touchLogLimit+touchLogClose {
		t.Fatalf("took %s", took)
	}
}
