package android

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	// touchAt is the tap's time in the tests, in nanoseconds of uptime, and ms one millisecond.
	touchAt = int64(5_000_000_000_000)
	ms      = int64(time.Millisecond)
	// allowed is how many milliseconds drawn gives a frame, which is more than one refresh at 60 Hz.
	allowed = 25

	columns13 = "Flags,FrameTimelineVsyncId,IntendedVsync,Vsync,InputEventId,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,FrameDeadline,FrameInterval,FrameStartTime,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,GpuCompleted,SwapBuffersCompleted,DisplayPresentTime,CommandSubmissionCompleted,"
	// columns16 has one more column, ahead of the ones that are read.
	columns16 = "Flags,FrameTimelineVsyncId,IntendedVsync,Vsync,InputEventId,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,FrameDeadline,FrameStartTime,FrameInterval,WorkloadTarget,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,GpuCompleted,SwapBuffersCompleted,DisplayPresentTime,CommandSubmissionCompleted,"
)

// drawn is a frame due at milliseconds after the touch that took took milliseconds.
func drawn(at, took, flags int64) frame {
	start := touchAt + at*ms
	end := start + took*ms
	return frame{flags: flags, intended: start, synced: start + ms/2, completed: end, deadline: start + allowed*ms, drawn: end}
}

// window prints one window's part of dumpsys gfxinfo framestats.
func window(name, columns string, frames ...frame) string {
	var out strings.Builder
	fmt.Fprintf(&out, "\n\t%s (visibility=0)\nWindow: %s\nTotal frames rendered: 9\n\n\n%s\n%s", name, name, frameListMark, columns)
	for _, f := range frames {
		out.WriteString("\n")
		for _, column := range strings.Split(strings.TrimSuffix(columns, ","), ",") {
			value := int64(9223372036854775807)
			switch column {
			case "Flags":
				value = f.flags
			case "IntendedVsync":
				value = f.intended
			case "SyncStart":
				value = f.synced
			case "FrameCompleted":
				value = f.completed
			case "FrameDeadline":
				value = f.deadline
			case "GpuCompleted":
				value = f.drawn
			case "HandleInputStart":
				value = f.began
			case "FrameStartTime":
				// Android 12 to 15 have the frame interval under this name.
				value = 16_666_667
			}
			fmt.Fprintf(&out, "%d,", value)
		}
	}
	return out.String() + "\n" + frameListMark + "\n\n"
}

func measure(t *testing.T, output string) protocol.Frames {
	t.Helper()
	frames, err := measureFrames(output, touchAt)
	if err != nil {
		t.Fatal(err)
	}
	return frames
}

func twice(output string) string { return output + secondRead + "\n" + output }

func TestFramesFindsOneFreeze(t *testing.T) {
	for _, columns := range []string{columns13, columns16} {
		got := measure(t, twice(window("app/Main", columns,
			drawn(-500, 200, 0), // before the tap
			drawn(4, 5, 0), drawn(20, 85, 0), drawn(120, 24, 0), drawn(140, 6, 0),
			drawn(2500, 300, 0), // after the window
		)))
		want := protocol.Frames{WindowMS: 1800, Drawn: 4, Late: 1, LongestMS: 85, LongestAt: 20, FirstAt: 4, LastAt: 146}
		if got != want {
			t.Fatalf("got  %+v\nwant %+v", got, want)
		}
	}
}

func TestFramesAreLateByAndroidsDeadline(t *testing.T) {
	with := func(change func(*frame)) frame {
		f := drawn(10, 40, 0)
		change(&f)
		return f
	}
	for _, test := range []struct {
		name       string
		frame      frame
		late       int
		noDeadline int
	}{
		{name: "missed", frame: drawn(10, 40, 0), late: 1},
		{name: "longer than a refresh, in time", frame: drawn(10, 24, 0)},
		{name: "exactly at the deadline", frame: drawn(10, allowed, 0), late: 1},
		// Android moves the deadline of a frame that waited behind a late one, and lists the moved one.
		{name: "moved deadline", frame: with(func(f *frame) { f.deadline += 20 * ms })},
		{name: "the drawing ended after the frame", frame: with(func(f *frame) { f.completed = f.intended + 5*ms }), late: 1},
		{name: "unknown deadline", frame: with(func(f *frame) { f.deadline = noDeadline }), noDeadline: 1},
		{name: "zero deadline", frame: with(func(f *frame) { f.deadline = 0 }), noDeadline: 1},
		{name: "overflowed deadline", frame: with(func(f *frame) { f.deadline = -9223372036854775000 }), noDeadline: 1},
		{name: "no end of drawing", frame: with(func(f *frame) { f.drawn = 0 }), noDeadline: 1},
	} {
		got := measure(t, twice(window("app/Main", columns13, test.frame)))
		if got.Drawn != 1 || got.Late != test.late || got.NoDeadline != test.noDeadline {
			t.Errorf("%s: %+v", test.name, got)
		}
	}
	without := strings.Replace(columns13, "FrameDeadline,", "", 1)
	if got := measure(t, twice(window("app/Main", without, drawn(10, 40, 0)))); got.Drawn != 1 || got.LongestMS != 40 || got.Late != 0 || got.NoDeadline != 1 {
		t.Errorf("no deadline column: %+v", got)
	}
}

func TestLongestFrameSaysHowLongItWaited(t *testing.T) {
	began := func(f frame, after int64) frame {
		f.began = f.intended + after
		return f
	}
	long := drawn(20, 85, 0)
	for _, test := range []struct {
		name  string
		began int64
		want  float64
	}{
		{name: "busy", began: long.intended + 34*ms, want: 34},
		{name: "the whole frame", began: long.completed, want: 85},
		{name: "zero", began: 0},
		{name: "before it was due", began: long.intended - 1},
		{name: "when it was due", began: long.intended},
		{name: "after it finished", began: long.completed + 1},
		{name: "overflowed", began: -9223372036854775000},
	} {
		long.began = test.began
		// The shorter frames waited too, on either side of the longest, and must not be the ones told.
		frames := []frame{began(drawn(4, 12, 0), 11*ms), long, began(drawn(120, 24, 0), 20*ms), began(drawn(-5, 90, 0), 80*ms), began(drawn(200, 110, 1), 90*ms)}
		for _, columns := range []string{columns13, columns16} {
			got := measure(t, twice(window("app/Main", columns, frames...)))
			want := protocol.Frames{WindowMS: 1800, Drawn: 3, Late: 1, LongestMS: 85, LongestAt: 20, LongestWaitMS: test.want, FirstAt: 4, LastAt: 144, Early: 1, EarlyLongest: 90, Marked: 1, MarkedLongest: 110}
			if got != want {
				t.Errorf("%s:\ngot  %+v\nwant %+v", test.name, got, want)
			}
		}
	}
	without := strings.Replace(columns13, "HandleInputStart,", "", 1)
	if got := measure(t, twice(window("app/Main", without, began(drawn(20, 85, 0), 34*ms)))); got.Drawn != 1 || got.LongestMS != 85 || got.Late != 1 || got.LongestWaitMS != 0 {
		t.Errorf("no column: %+v", got)
	}
}

func TestFrameUnderWayAtTheTapIsNotTheTaps(t *testing.T) {
	got := measure(t, twice(window("app/Main", columns13, drawn(-5, 90, 0), drawn(100, 8, 0))))
	if got.Drawn != 1 || got.LongestMS != 8 || got.Late != 0 || got.Early != 1 || got.EarlyLongest != 90 {
		t.Fatalf("got %+v", got)
	}
}

func TestFramesAndroidMarksAreSetApart(t *testing.T) {
	got := measure(t, twice(window("app/Main", columns13, drawn(10, 110, 1), drawn(130, 7, 0), drawn(150, 700, skippedFrame), drawn(170, 700, skippedFrame|2))))
	if got.Drawn != 1 || got.LongestMS != 7 || got.Marked != 1 || got.MarkedLongest != 110 {
		t.Fatalf("got %+v", got)
	}
}

func TestFramesOfEachWindowCountOnce(t *testing.T) {
	// The dialog and the activity draw at the same moment, which is two frames.
	first := window("app/Main", columns13, drawn(10, 6, 0)) + window("app/Dialog", columns13, func() frame { f := drawn(10, 9, 0); f.synced += ms; return f }())
	if got := measure(t, twice(first)); got.Drawn != 2 || got.LongestMS != 9 || got.Lost {
		t.Fatalf("got %+v", got)
	}
}

func many(from, count int64) []frame {
	var frames []frame
	for index := range count {
		frames = append(frames, drawn(from+index*8, 5, 0))
	}
	return frames
}

func TestLostFramesAreFoundPerWindow(t *testing.T) {
	half := frameListSize/2 + 10
	for _, test := range []struct {
		name, output string
		lost         bool
	}{
		{name: "full, all after the tap", output: twice(window("app/Main", columns13, many(100, frameListSize)...)), lost: true},
		{name: "full, from before the tap", output: twice(window("app/Main", columns13, many(-40, frameListSize)...))},
		{name: "two windows, neither full", output: twice(window("app/Main", columns13, many(1, int64(half))...) + window("app/Dialog", columns13, many(2, int64(half))...))},
		{name: "one of two is full", output: twice(window("app/Main", columns13, many(-40, 5)...) + window("app/Dialog", columns13, many(100, frameListSize)...)), lost: true},
		// The first read still had what the second one no longer has.
		{name: "full by the second read", output: window("app/Main", columns13, many(-16, frameListSize)...) + secondRead + "\n" + window("app/Main", columns13, many(8, frameListSize)...)},
	} {
		if got := measure(t, test.output); got.Lost != test.lost {
			t.Errorf("%s: %+v", test.name, got)
		}
	}
	got := measure(t, window("app/Main", columns13, many(-16, frameListSize)...)+secondRead+"\n"+window("app/Main", columns13, many(8, frameListSize)...))
	if got.Drawn != frameListSize+1 || got.Early != 0 {
		t.Fatalf("the two reads did not add up: %+v", got)
	}
}

func TestFreezeThatOutlastsTheWindow(t *testing.T) {
	stuck := drawn(1700, 900, 0)
	pending := stuck
	// The line still has the end of the frame that used it before.
	pending.completed = touchAt - 1000*ms
	before := window("app/Main", columns13, drawn(5, 5, 0), pending)
	if got := measure(t, before+secondRead+"\n"+window("app/Main", columns13, drawn(5, 5, 0), stuck)); got.Drawn != 2 || got.LongestMS != 900 || got.Unfinished != 0 {
		t.Fatalf("the finished frame was not picked up: %+v", got)
	}
	if got := measure(t, twice(before)); got.Drawn != 1 || got.Unfinished != 1 {
		t.Fatalf("the unfinished frame was hidden: %+v", got)
	}
	failed := "** Graphics info for pid 1 [app] **\n" + noAnswer + ": ProcessRecord{1 app}\n"
	if _, err := measureFrames(twice(failed), touchAt); err == nil || !strings.Contains(err.Error(), "may still be frozen") {
		t.Fatalf("got %v", err)
	}
}

func TestFramesThatCannotBeRead(t *testing.T) {
	for output, message := range map[string]string{
		"No process found for: app\n":               "no window of the app",
		window("app/Main", "Flags,IntendedVsync,,"): "no SyncStart column",
	} {
		if _, err := measureFrames(twice(output), touchAt); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("got %v, want %q", err, message)
		}
	}
}

func TestFrameScriptParses(t *testing.T) {
	if output, err := exec.Command("/bin/sh", "-n", "-c", fmt.Sprintf(frameScript, "com.example.app")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

// measuringAndroid is a fake emulator with an opened app. Its helper logs its requests and answers
// a timed tap at touchAt. The list of frames is the file named frames, and a dumpsys without that
// file fails.
func measuringAndroid(t *testing.T) (*androidBackend, string) {
	t.Helper()
	directory := t.TempDir()
	script := `#!/bin/sh
d="` + directory + `"
[ "$1" = start-server ] && exit 0
case "$3 $4" in
"shell -T") ;;
"shell dumpsys gfxinfo"*) echo "dumpsys" >> "$d/requests"; exec /bin/cat "$d/frames" ;;
*) exit 0 ;;
esac
echo "ready 1"
while read id op rest; do
  echo "$op" >> "$d/requests"
  case $op in
  timed-tap) body="live ` + fmt.Sprint(touchAt/ms) + `" ;;
  refresh-rate) body=60.000004 ;;
  *) body= ;;
  esac
  printf 'ok %s %s\n%s' "$id" "${#body}" "$body"
done
`
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	a := openFakeAndroid(t)
	a.app = "com.example.app"
	return a, directory
}

func TestMeasuredTapReadsNothingUntilTheWindowEnds(t *testing.T) {
	a, directory := measuringAndroid(t)
	if err := os.WriteFile(filepath.Join(directory, "frames"), []byte(twice(window("app/Main", columns13, drawn(20, 85, 0)))), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	result, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Frames: true})
	if err != nil || result.Inert || result.Frames.Unavailable != "" || result.Frames.LongestMS != 85 || result.Frames.Late != 1 || result.Frames.RefreshHz < 60 || result.Frames.App != "com.example.app" {
		t.Fatalf("%+v, %v", result.Frames, err)
	}
	if time.Since(start) < frameWindow {
		t.Fatal("the window was cut short")
	}
	requests, _ := os.ReadFile(filepath.Join(directory, "requests"))
	if string(requests) != "timed-tap\nrefresh-rate\ndumpsys\n" {
		t.Fatalf("requests: %q", requests)
	}
}

func TestMeasuredTapSurvivesAFailedRead(t *testing.T) {
	a, directory := measuringAndroid(t)
	result, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Frames: true})
	if err != nil || result.Frames == nil || result.Frames.Unavailable == "" {
		t.Fatalf("%+v, %v", result, err)
	}
	requests, _ := os.ReadFile(filepath.Join(directory, "requests"))
	if strings.Count(string(requests), "timed-tap") != 1 {
		t.Fatalf("requests: %q", requests)
	}
}

func TestMeasuredTapNeedsAnOpenedApp(t *testing.T) {
	a, directory := measuringAndroid(t)
	a.app = ""
	if _, err := a.Call(context.Background(), protocol.Command{Op: "tap", X: 1, Y: 2, Frames: true}); !errors.Is(err, protocol.ErrNotSent) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "requests")); !os.IsNotExist(err) {
		t.Fatal("something was sent")
	}
}
