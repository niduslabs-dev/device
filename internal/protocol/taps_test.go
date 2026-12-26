package protocol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseTapTarget(t *testing.T) {
	for word, want := range map[string]tapTarget{
		"4":              {name: "4", times: 1},
		"e12:x5":         {name: "e12", times: 5, repeats: true},
		"Delete:800ms":   {name: "Delete", times: 1, hold: 800 * time.Millisecond, holds: true},
		"Delete:1.2s":    {name: "Delete", times: 1, hold: 1200 * time.Millisecond, holds: true},
		"A: b:x2":        {name: "A: b", times: 2, repeats: true},
		"Delete:x999999": {name: "Delete", times: MaxTaps + 1, repeats: true},
		"Total: 5":       {name: "Total: 5", times: 1},
		"12:30":          {name: "12:30", times: 1},
		"Delete:5x":      {name: "Delete:5x", times: 1},
		"Delete:x0":      {name: "Delete:x0", times: 1},
		":x5":            {name: ":x5", times: 1},
		":":              {name: ":", times: 1},
	} {
		if got := parseTapTarget(word); got != want {
			t.Errorf("%q: got %+v", word, got)
		}
	}
	for word, want := range map[string]string{"4": "", "Delete:x5": ":x5", "Total: 5": "", "e3:800ms": ":800ms"} {
		if got := TapSuffix(word); got != want {
			t.Errorf("%q: suffix %q", word, got)
		}
	}
}

func TestTapsLimits(t *testing.T) {
	for name, test := range map[string]struct {
		targets []string
		gap     time.Duration
		want    string
	}{
		"plain":                 {[]string{"4", "5"}, DefaultGap, ""},
		"fastest":               {[]string{"4"}, MinGap, ""},
		"slowest":               {[]string{"4"}, MaxGap, ""},
		"most taps":             {[]string{"4:x49", "5"}, DefaultGap, ""},
		"longest":               {[]string{"4:x50"}, 200 * time.Millisecond, ""},
		"longest hold":          {[]string{"4:10s"}, DefaultGap, ""},
		"no targets":            {nil, DefaultGap, "at least one"},
		"empty target":          {[]string{"4", " "}, DefaultGap, "empty"},
		"too fast":              {[]string{"4"}, 29 * time.Millisecond, "--gap takes"},
		"too slow":              {[]string{"4"}, 301 * time.Millisecond, "--gap takes"},
		"no gap":                {[]string{"4"}, 0, "--gap takes"},
		"too many":              {[]string{"4:x50", "5"}, MinGap, "at most 50 taps"},
		"too many in one":       {[]string{"4:x99999999999999999999"}, MinGap, "at most 50 taps"},
		"too long":              {[]string{"4:x34"}, MaxGap, "would take 10.2s"},
		"too long with a hold":  {[]string{"4:9950ms", "5"}, DefaultGap, "would take 10.15s"},
		"just fits with a hold": {[]string{"4:9800ms", "5"}, DefaultGap, ""},
		"gaps after holds":      {[]string{"4:3s", "5:3s", "0:3s", "4"}, MaxGap, "would take 10.2s"},
		"fits as asked only":    {[]string{"4:x41"}, 240 * time.Millisecond, "would take 10.25s"},
		"just fits rounded":     {[]string{"4:x40"}, 240 * time.Millisecond, ""},
		"short hold":            {[]string{"4:0ms"}, DefaultGap, "a hold takes"},
		"long hold":             {[]string{"4:11s"}, DefaultGap, "a hold takes"},
	} {
		err := Request{Op: "taps", Targets: test.targets, Gap: test.gap}.Validate()
		if (test.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFrameGap(t *testing.T) {
	for asked, frames := range map[time.Duration]int{
		MinGap: 2, 33 * time.Millisecond: 2, 40 * time.Millisecond: 3, 50 * time.Millisecond: 3, 60 * time.Millisecond: 4,
		80 * time.Millisecond: 5, DefaultGap: 6, 101 * time.Millisecond: 7, MaxGap: 18,
	} {
		got := FrameGap(asked)
		if got < asked || got != time.Duration(frames)*time.Second/60 {
			t.Errorf("%s: got %s, want %d frames", asked, got, frames)
		}
	}
}

func key(label string, x, order int) Element {
	return Element{Role: "button", Label: label, X: x, Y: 1000, Width: 100, Height: 100, Order: order, End: order, Blocks: true}
}

func label(role, text string, order int) Element {
	return Element{Role: role, Label: text, X: order * 200, Y: 200, Width: 100, Height: 50, Order: order, End: order}
}

func padScreen(more ...Element) Result {
	return Result{FrameUnit: "px", Height: 2000, Elements: append([]Element{
		key("4", 0, 1), key("5", 200, 2), key("0", 400, 3), key("Delete", 600, 4),
	}, more...)}
}

// tapPad prints a screen and runs taps on it. Each run that is sent changes the screen to after.
func tapPad(t *testing.T, printed, after Result, answer func(Command) (Result, error), request Request) (Response, []Command, Observed) {
	t.Helper()
	screen := printed
	var sent []Command
	executor := &Executor{Observe: true, Backend: funcBackend(func(command Command) (Result, error) {
		if command.Op == "snapshot" {
			return screen, nil
		}
		sent = append(sent, command)
		screen = after
		return answer(command)
	})}
	see(t, executor)
	request.Op = "taps"
	if request.Gap == 0 {
		request.Gap = DefaultGap
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	return executor.Execute(context.Background(), request), sent, executor.Observed()
}

func evenly(gap time.Duration) func(Command) (Result, error) {
	return func(command Command) (Result, error) {
		var downs []time.Duration
		for index := range command.Taps {
			downs = append(downs, time.Second+time.Duration(index)*gap)
		}
		return Result{TapsSent: TapsSent{Downs: func() []time.Duration { return downs }, Unwatched: true}}, nil
	}
}

func TestTapsAreOneCommand(t *testing.T) {
	after := padScreen(label("text", "4500", 5))
	response, sent, observed := tapPad(t, padScreen(), after, evenly(33*time.Millisecond),
		Request{Targets: []string{"4", "e2:x2", "Delete:800ms", "0"}, Gap: MinGap})
	hold := 800 * time.Millisecond
	want := []TapPoint{{X: 50, Y: 1050}, {X: 250, Y: 1050}, {X: 250, Y: 1050}, {X: 650, Y: 1050, Hold: hold}, {X: 450, Y: 1050}}
	if response.Failure != nil || len(sent) != 1 || !reflect.DeepEqual(sent[0].Taps, want) || sent[0].Gap != MinGap {
		t.Fatalf("response %+v, sent %+v", response.Failure, sent)
	}
	if response.Taps == nil || response.Taps.Line() != "5 taps, gap 30 ms asked, 33 ms measured\n" {
		t.Fatalf("report %+v", response.Taps)
	}
	if response.Note != "" || response.Changes == nil || len(response.Changes.Added) != 1 {
		t.Fatalf("screen %+v", response.Result)
	}
	if !observed.Sent || !reflect.DeepEqual(observed.Taps, []ObservedTap{{Ref: "e1", X: 50, Y: 1050}, {Ref: "e2", X: 250, Y: 1050}, {Ref: "e4", X: 650, Y: 1050}, {Ref: "e3", X: 450, Y: 1050}}) {
		t.Fatalf("observed %+v", observed)
	}
}

func TestTapsRefusals(t *testing.T) {
	cover := key("Banner", 390, 9)
	cover.Width = 120
	refLabel := key("e1", 800, 10)
	colon := key("Room:5", 800, 10)
	for name, test := range map[string]struct {
		screen  Result
		targets []string
		want    []string
	}{
		"missing last":      {padScreen(), []string{"4", "5", "9"}, []string{`"9" is not on the last printed screen`}},
		"missing ref":       {padScreen(), []string{"e77"}, []string{`"e77" is not on`}},
		"two controls":      {padScreen(key("5", 800, 5)), []string{"4", "5"}, []string{`"5" is the label of 2 controls (e2, e5)`}},
		"only text":         {padScreen(label("text", "7", 5)), []string{"4", "7"}, []string{`"7"`, "not as a control"}},
		"covered":           {padScreen(cover), []string{"4", "0"}, []string{`"0" (e3) is under button "Banner"`}},
		"covered ref":       {padScreen(cover), []string{"4", "e3"}, []string{`e3 is under button "Banner"`}},
		"number first":      {padScreen(), []string{"Delete:5x"}, []string{"Delete:x5", "Delete:800ms", "doesn't know"}},
		"no unit":           {padScreen(), []string{"Delete:800"}, []string{"Delete:x5", "Delete:800ms"}},
		"none":              {padScreen(), []string{"Delete:x0"}, []string{"Delete:x5"}},
		"mistyped on a ref": {padScreen(), []string{"e4:X5"}, []string{"e4:x5"}},
		"two suffixes":      {padScreen(), []string{"Delete:x5:800ms"}, []string{"two suffixes"}},
		"not a suffix":      {padScreen(), []string{"Delete:all"}, []string{`"Delete:all" is not on`}},
		"unknown name":      {padScreen(), []string{"Clear:5x"}, []string{`"Clear:5x" is not on`}},
	} {
		t.Run(name, func(t *testing.T) {
			response, sent, observed := tapPad(t, test.screen, test.screen, evenly(DefaultGap), Request{Targets: test.targets})
			if response.Failure == nil || len(sent) != 0 || observed.Sent || response.Taps != nil {
				t.Fatalf("response %+v, sent %+v", response, sent)
			}
			for _, part := range append(test.want, "nothing was sent") {
				if !strings.Contains(response.Failure.Message, part) {
					t.Errorf("%q is not in %q", part, response.Failure.Message)
				}
			}
		})
	}
	for name, test := range map[string]struct {
		screen Result
		target string
		x      int
	}{
		"a text with the same label":  {padScreen(label("text", "5", 5)), "5", 250},
		"a ref wins over a label":     {padScreen(refLabel), "e1", 50},
		"a label with a colon":        {padScreen(colon), "Room:5", 850},
		"a label with extra spaces":   {padScreen(key("All  clear", 800, 5)), "All clear", 850},
		"a label with a colon, twice": {padScreen(colon), "Room:5:x2", 850},
	} {
		response, sent, _ := tapPad(t, test.screen, test.screen, evenly(DefaultGap), Request{Targets: []string{test.target}})
		if response.Failure != nil || len(sent) != 1 || sent[0].Taps[0].X != test.x {
			t.Errorf("%s: %+v, sent %+v", name, response.Failure, sent)
		}
	}
}

func TestTapsReport(t *testing.T) {
	at := func(milliseconds ...int) func() []time.Duration {
		var downs []time.Duration
		for _, ms := range milliseconds {
			downs = append(downs, time.Duration(ms)*time.Millisecond)
		}
		return func() []time.Duration { return downs }
	}
	three := []string{"4", "5", "0"}
	for name, test := range map[string]struct {
		targets []string
		sent    TapsSent
		want    string
	}{
		"measured":       {three, TapsSent{Downs: at(5, 104, 205)}, "3 taps, gap 100 ms asked, 101 ms measured\n"},
		"one late":       {[]string{"4:x4"}, TapsSent{Downs: at(0, 100, 200, 440)}, "4 taps, gap 100 ms asked, 100 ms measured, the longest 240 ms\n"},
		"no clock":       {three, TapsSent{}, "3 taps, gap 100 ms asked, not measured\n"},
		"no answer":      {three, TapsSent{Downs: at()}, "3 taps, gap 100 ms asked, not measured\n"},
		"one missing":    {three, TapsSent{Downs: at(0, 100)}, "3 taps, gap 100 ms asked, not measured\n"},
		"out of order":   {three, TapsSent{Downs: at(0, 200, 100)}, "3 taps, gap 100 ms asked, not measured\n"},
		"after a hold":   {[]string{"4", "5:800ms", "0"}, TapsSent{Downs: at(0, 100, 900)}, "3 taps, gap 100 ms asked, 100 ms measured\n"},
		"only a hold":    {[]string{"5:800ms", "0"}, TapsSent{}, "2 taps\n"},
		"one":            {[]string{"4"}, TapsSent{}, "1 tap\n"},
		"stopped":        {three, TapsSent{StoppedAfter: 2, Downs: at(0, 100)}, "stopped after 2 of 3 taps, gap 100 ms asked, 100 ms measured\n"},
		"stopped at one": {three, TapsSent{StoppedAfter: 1}, "stopped after 1 of 3 taps\n"},
	} {
		t.Run(name, func(t *testing.T) {
			response, _, _ := tapPad(t, padScreen(), padScreen(label("text", "x", 5)), func(Command) (Result, error) {
				return Result{TapsSent: test.sent}, nil
			}, Request{Targets: test.targets})
			if response.Failure != nil || response.Taps == nil || response.Taps.Line() != test.want {
				t.Fatalf("%+v, %+v", response.Failure, response.Taps)
			}
		})
	}
}

func TestTapsNoteKeysThatWent(t *testing.T) {
	rows := Result{FrameUnit: "px", Height: 2000, Elements: []Element{key("Row 1", 0, 1), key("Row 2", 200, 2), key("5", 400, 3)}}
	upper, lower := padScreen(key("H", 800, 5)), padScreen(key("h", 800, 5))
	for name, test := range map[string]struct {
		printed, after Result
		targets        []string
		watched        bool
		want           bool
	}{
		"gone":                      {padScreen(), rows, []string{"4", "5"}, false, true},
		"gone by the last tap only": {padScreen(), rows, []string{"5", "4"}, false, false},
		"still there":               {padScreen(), padScreen(label("text", "45", 5)), []string{"4", "5"}, false, false},
		"one tap":                   {padScreen(), rows, []string{"4"}, false, false},
		"a watching backend":        {padScreen(), rows, []string{"4", "5"}, true, false},
		"a letter key's case":       {upper, lower, []string{"H", "4"}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			for _, expect := range []string{"", "Row 1"} {
				if expect != "" && !hasVisibleLabel(test.after, expect) {
					continue
				}
				response, sent, _ := tapPad(t, test.printed, test.after, func(Command) (Result, error) {
					return Result{TapsSent: TapsSent{Unwatched: !test.watched}}, nil
				}, Request{Targets: test.targets, Expect: expect})
				if response.Failure != nil || len(sent) != 1 || strings.Contains(response.Note, "may have landed") != test.want {
					t.Fatalf("%+v, note %q", response.Failure, response.Note)
				}
			}
		})
	}
}

func TestTapsExpect(t *testing.T) {
	response, sent, _ := tapPad(t, padScreen(), padScreen(), evenly(DefaultGap), Request{Targets: []string{"4"}, Expect: "5"})
	if response.Failure == nil || response.Failure.Code != "expect_already_visible" || len(sent) != 0 {
		t.Fatalf("%+v, sent %+v", response.Failure, sent)
	}
	after := padScreen(label("text", "Done", 5))
	response, _, _ = tapPad(t, padScreen(), after, evenly(DefaultGap), Request{Targets: []string{"4", "5"}, Expect: "Done"})
	if response.Failure != nil || response.Taps == nil || response.Taps.MeasuredMS != 100 {
		t.Fatalf("%+v, %+v", response.Failure, response.Taps)
	}
}

func TestTapsExpectAfterAStop(t *testing.T) {
	for stopped, want := range map[int]string{0: "The taps were sent, but", 2: "The run stopped after 2 of 3 taps, but"} {
		screen := padScreen()
		executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
			if command.Op == "snapshot" {
				return screen, nil
			}
			return Result{TapsSent: TapsSent{StoppedAfter: stopped}}, nil
		})}
		see(t, executor)
		response := executor.Execute(context.Background(), Request{Op: "taps", Targets: []string{"4", "5", "0"}, Gap: DefaultGap, Expect: "Done"})
		if response.Failure == nil || response.Failure.Code != "expect_not_seen" || !strings.HasPrefix(response.Failure.Message, want) {
			t.Errorf("stopped after %d: got %+v", stopped, response.Failure)
		}
	}
}

func TestTapsAreSentOnce(t *testing.T) {
	for code, failed := range map[string]error{
		"outcome_unknown": errors.New("lost response"),
		"not_sent":        fmt.Errorf("%w: this Xcode has no way", ErrNotSent),
		"unsupported":     ErrUnsupported,
		"backend_stopped": ErrBackendStopped,
	} {
		response, sent, observed := tapPad(t, padScreen(), padScreen(), func(Command) (Result, error) { return Result{}, failed }, Request{Targets: []string{"4", "5"}})
		if response.Failure == nil || response.Failure.Code != code || len(sent) != 1 || response.Taps != nil {
			t.Errorf("%s: %+v, sent %d times", code, response.Failure, len(sent))
		}
		if wasSent := code != "not_sent" && code != "unsupported"; observed.Sent != wasSent {
			t.Errorf("%s: observed as sent: %v", code, observed.Sent)
		}
	}
}

func TestTapsTimeoutHasRoomForTheRun(t *testing.T) {
	executor := &Executor{}
	var left time.Duration
	executor.Backend = fakeBackend{call: func(ctx context.Context, command Command) (Result, error) {
		if command.Op == "taps" {
			deadline, _ := ctx.Deadline()
			left = time.Until(deadline)
			return Result{}, ErrNotSent
		}
		return padScreen(), nil
	}}
	see(t, executor)
	executor.Execute(context.Background(), Request{Op: "taps", Targets: []string{"4:4s", "4:4s"}, Gap: MaxGap})
	if want := 8*time.Second + MaxGap + actionTimeout; left < want-time.Second || left > want {
		t.Fatalf("got %s, want about %s", left, want)
	}
}

// Taps on a system dialog are aimed from a fresh read, and refused when it isn't the printed one.
func TestTapsAndSystemDialogs(t *testing.T) {
	dialog := func(y int, labels ...string) Result {
		screen := Result{FrameUnit: "point", Elements: []Element{{Role: systemDialogRole, Label: "Allow?", Width: 300, Height: 300}}}
		for index, label := range labels {
			screen.Elements = append(screen.Elements, Element{Role: "button", Label: label, X: 10, Y: y + index*100, Width: 100, Height: 40, Order: index + 1, End: index + 1, Blocks: true})
		}
		return screen
	}
	for name, test := range map[string]struct {
		printed, now Result
		targets      []string
		points       []TapPoint
	}{
		"moved":    {dialog(100, "Yes", "No"), dialog(140, "Yes", "No"), []string{"No", "Yes"}, []TapPoint{{X: 60, Y: 260}, {X: 60, Y: 160}}},
		"changed":  {dialog(100, "Yes", "No"), dialog(100, "Yes"), []string{"Yes", "No"}, nil},
		"gone":     {dialog(100, "Yes"), padScreen(), []string{"Yes"}, nil},
		"appeared": {padScreen(), dialog(100, "4"), []string{"4"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			screen := test.printed
			var sent []Command
			executor := &Executor{Backend: funcBackend(func(command Command) (Result, error) {
				if command.Op != "snapshot" {
					sent = append(sent, command)
				}
				return screen, nil
			})}
			executor.Execute(context.Background(), Request{Op: "see"})
			screen = test.now
			response := executor.Execute(context.Background(), Request{Op: "taps", Targets: test.targets, Gap: DefaultGap})
			if test.points == nil {
				if response.Failure == nil || response.Failure.Code != "not_sent" || len(sent) != 0 {
					t.Fatalf("%+v, sent %+v", response.Failure, sent)
				}
				return
			}
			if response.Failure != nil || len(sent) != 1 || !slices.Equal(sent[0].Taps, test.points) {
				t.Fatalf("%+v, sent %+v", response.Failure, sent)
			}
		})
	}
}

// keyedBackend leaves the keyboard's keys out of its screens, like Android's.
type keyedBackend struct {
	funcBackend
	keyboard Keyboard
	err      error
	reads    *int
}

func (b keyedBackend) Keys(context.Context) (Keyboard, error) {
	*b.reads++
	return b.keyboard, b.err
}

func TestTapsFindKeysOfAKeyboard(t *testing.T) {
	keyboard := Element{Role: keyboardRole, Y: 1200, Width: 1000, Height: 800, Order: 90, End: 90}
	key := func(label string, x int) Element {
		return Element{Role: "key", Label: label, X: x, Y: 1300, Width: 100, Height: 100, Blocks: true}
	}
	keys := []Element{key("4", 0), key("5", 200), key("0", 400), key("Delete", 600)}
	control := func(label string, y, order int) Element {
		return Element{Role: "button", Label: label, Y: y, Width: 100, Height: 100, Order: order, End: order, Blocks: true}
	}
	plus, under := control("+", 300, 1), control("Danger", 1300, 2)
	text := Element{Role: "text", Label: "4", Y: 100, Width: 100, Height: 50, Order: 3, End: 3}
	for name, test := range map[string]struct {
		screen  []Element
		keys    []Element
		err     error
		targets []string
		want    []TapPoint
		says    string
		reads   int
	}{
		"mixed": {[]Element{plus, text, keyboard}, keys, nil, []string{"4", "+", "0:x2", "Delete:800ms"},
			[]TapPoint{{X: 50, Y: 1350, Key: true}, {X: 50, Y: 350}, {X: 450, Y: 1350, Key: true}, {X: 450, Y: 1350, Key: true}, {X: 650, Y: 1350, Hold: 800 * time.Millisecond, Key: true}}, "", 1},
		"a ref reads no keys": {[]Element{plus, keyboard}, keys, nil, []string{"e1"}, []TapPoint{{X: 50, Y: 350}}, "", 0},
		"no keyboard":         {[]Element{plus}, keys, nil, []string{"4"}, nil, `"4" is not on the last printed screen, so`, 0},
		"under the keyboard":  {[]Element{plus, under, keyboard}, keys, nil, []string{"4", "Danger"}, nil, "under the keyboard", 1},
		"a key and a control": {[]Element{control("5", 300, 1), keyboard}, keys, nil, []string{"4", "5"}, nil, "also the label of a control (e1)", 1},
		"not a key":           {[]Element{plus, keyboard}, keys, nil, []string{"4", "x"}, nil, "not a key of the keyboard", 1},
		"mistyped suffix":     {[]Element{plus, keyboard}, keys, nil, []string{"Delete:5x"}, nil, "Delete:x5", 1},
		"no character shown":  {[]Element{plus, keyboard}, keys[3:], nil, []string{"4"}, nil, "not a key of the keyboard", 1},
		"closed meanwhile":    {[]Element{plus, keyboard}, nil, ErrNoKeyboard, []string{"4"}, nil, "has closed", 1},
		"unreadable":          {[]Element{plus, keyboard}, nil, errors.New("broken"), []string{"4"}, nil, "could not be read", 1},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []Command
			reads := 0
			executor := &Executor{Observe: true, Backend: keyedBackend{keyboard: Keyboard{Keys: test.keys, Editable: true}, err: test.err, reads: &reads, funcBackend: func(command Command) (Result, error) {
				if command.Op == "snapshot" {
					return Result{FrameUnit: "px", Height: 2000, Elements: test.screen}, nil
				}
				sent = append(sent, command)
				return evenly(DefaultGap)(command)
			}}}
			see(t, executor)
			response := executor.Execute(context.Background(), Request{Op: "taps", Targets: test.targets, Gap: DefaultGap})
			if reads != test.reads {
				t.Errorf("the keys were read %d times", reads)
			}
			if test.want == nil {
				if response.Failure == nil || len(sent) != 0 || !strings.Contains(response.Failure.Message, test.says) || !strings.Contains(response.Failure.Message, "nothing was sent") {
					t.Fatalf("got %+v, sent %+v", response.Failure, sent)
				}
				return
			}
			if response.Failure != nil || len(sent) != 1 || !reflect.DeepEqual(sent[0].Taps, test.want) {
				t.Fatalf("got %+v, sent %+v", response.Failure, sent)
			}
			for index, touched := range executor.Observed().Taps {
				if wantKey := touched.Y == 1350; touched.Key != wantKey || touched.Key != (touched.Ref == "") {
					t.Errorf("target %d observed as %+v", index, touched)
				}
			}
		})
	}
}

func TestTapsPressKeysThatTheKeyboardHides(t *testing.T) {
	control := func(label string, y, order int) Element {
		return Element{Role: "button", Label: label, Y: y, Width: 1000, Height: 100, Order: order, End: order, Blocks: true}
	}
	toolbar := Element{Role: keyboardRole, Y: 900, Width: 150, Height: 700, Order: 90, End: 90}
	keys := []Element{
		{Role: "key", Label: "Delete", Y: 1000, Width: 100, Height: 100, Blocks: true},
		{Role: "key", Label: "Enter", Y: 1200, Width: 100, Height: 100, Blocks: true},
	}
	number, text := Keyboard{Keys: keys, Editable: true}, Keyboard{Keys: keys, Editable: true, Letters: true}
	plus := control("+", 300, 1)
	for name, test := range map[string]struct {
		control  Element
		keyboard Keyboard
		targets  []string
		want     []TapPoint
		says     string
	}{
		"with a drawn button":    {plus, number, []string{"4", "+", "0:x2", "Delete"}, []TapPoint{{Press: "4"}, {X: 500, Y: 350}, {Press: "0"}, {Press: "0"}, {Press: "Delete"}}, ""},
		"a shown key is touched": {plus, number, []string{"Delete:800ms", "+"}, []TapPoint{{X: 50, Y: 1050, Hold: 800 * time.Millisecond, Key: true}, {X: 500, Y: 350}}, ""},
		"only the button":        {plus, number, []string{"+"}, []TapPoint{{X: 500, Y: 350}}, ""},
		"a hold":                 {plus, number, []string{"4", "Delete:800ms"}, nil, "can't be held"},
		"another key among them": {plus, number, []string{"4", "Enter"}, nil, `"Enter" can't be sent as a key press`},
		"a word":                 {plus, number, []string{"45"}, nil, "only single characters and Delete"},
		"no field":               {plus, Keyboard{Keys: keys}, []string{"4"}, nil, "no text field has the focus"},
		"a digit on a control":   {control("5", 300, 1), number, []string{"5"}, nil, "also the label of a control (e1)"},
		"its ref":                {control("5", 300, 1), number, []string{"e1"}, []TapPoint{{X: 500, Y: 350}}, ""},
		"a letter on a control":  {control("k", 300, 1), text, []string{"k"}, nil, "also the label of a control (e1)"},
		"a letter for a number":  {control("k", 300, 1), number, []string{"k"}, []TapPoint{{X: 500, Y: 350}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []Command
			executor := &Executor{Observe: true, Backend: keyedBackend{keyboard: test.keyboard, reads: new(int), funcBackend: func(command Command) (Result, error) {
				if command.Op == "snapshot" {
					return Result{FrameUnit: "px", Height: 2000, Elements: []Element{test.control, toolbar}}, nil
				}
				sent = append(sent, command)
				return evenly(DefaultGap)(command)
			}}}
			see(t, executor)
			response := executor.Execute(context.Background(), Request{Op: "taps", Targets: test.targets, Gap: DefaultGap})
			if test.want == nil {
				if response.Failure == nil || len(sent) != 0 || !strings.Contains(response.Failure.Message, test.says) || !strings.Contains(response.Failure.Message, "nothing was sent") {
					t.Fatalf("got %+v, sent %+v", response.Failure, sent)
				}
				return
			}
			if response.Failure != nil || len(sent) != 1 || !reflect.DeepEqual(sent[0].Taps, test.want) {
				t.Fatalf("got %+v, sent %+v", response.Failure, sent)
			}
			pressed := slices.ContainsFunc(test.want, func(tap TapPoint) bool { return tap.Press != "" })
			if response.Taps.KeyPresses != pressed || strings.Contains(response.Taps.Line(), "sent as key presses, not touches") != pressed {
				t.Errorf("report %+v", response.Taps)
			}
			for index, touched := range executor.Observed().Taps {
				if touched.Key != (touched.Ref == "") {
					t.Errorf("target %d observed as %+v", index, touched)
				}
			}
		})
	}
}
