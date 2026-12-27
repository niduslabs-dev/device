package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/session"
	"niduslabs.dev/device/internal/trail"
	"niduslabs.dev/device/internal/update"
	"niduslabs.dev/device/internal/version"
)

const defaultMetroPort = 8081

const usage = `device                           who has what
device use ios|android --as <name> [--keep <duration>] [--wait <duration>]
                                 reserve a device, prints a short id. It is freed after 10m with
                                 no calls; --keep 30m makes that longer, up to 1h. While others
                                 wait for it, 2m with no calls frees it, whatever --keep says.
                                 If it is taken, --wait 10m queues for it, up to 1h
device <id> open <app or link>   bundle id, package name, or a link such as myapp://path
device <id> tap <ref> [--expect <label>] [--frames] [--trace <file>]
                                 --frames: how long the app's frames took after the tap (Android)
                                 --trace: save a Perfetto trace of the tap (Android)
device <id> taps <ref or label>... [--gap <duration>] [--expect <label>]
                                 tap several controls quickly, with no read in between:
                                   taps 4 5 0 + 1 2 0
                                   taps Delete:x5              tap it 5 times
                                   taps 4 5 0 Delete:800ms 7   hold it for 800 ms
                                 --gap is from the start of a tap to the start of the next: 30ms to
                                 300ms, 100ms by default. Up to 50 taps and 10s in one call
device <id> type <ref> <text>    replace a field's text
device <id> hold <ref>           long press
device <id> scroll up|down       scroll and swipe stay above the keyboard
device <id> swipe left|right|up|down [<ref>]
                                 the way the finger moves: down pulls to refresh or closes a sheet
device <id> install <path>       a .app on the simulator, an .apk on Android
device <id> back
device <id> home                 press Home; on iOS, open an app to tap again
device <id> hide-keyboard        close the keyboard without going back or submitting
device <id> relaunch [app]       stop and start the opened app, or the one named
device <id> relaunch <link>      stop the opened app and start it with the link, in one go
device <id> stop [app]           close the opened app, or the one named, and keep its data
device <id> set appearance light|dark
device <id> set text-size small|normal|large|accessibility
                                 for the whole device; done puts back what it was
device <id> wait <label> [--timeout <seconds>]
                                 until the label is on screen, 10 seconds by default. Or:
                                   wait Loading --gone               until nothing has this label
                                   wait 570 --contains               a label or value has this in it
                                   wait "Wi-Fi" --value on           the element has exactly this value
                                 --gone and --contains can go together
device <id> run <file>           run a file of these commands in one call, one on a line without
                                 "device <id>". A line that starts with # is a comment, and
                                 run - reads standard input:
                                   open myapp://home
                                   tap "Add expense"
                                   type "Description" "Dinner"
                                   wait "Saved"
                                   shot saved.png
                                 tap, hold and type take a label there. tap Krrish --contains is
                                 for the one control with this in its label, and so is hold.
                                 If several have the same label, --beside is for the one with
                                 exactly this text in its row, such as the name next to a box:
                                   type "0" "250" --beside "Vikram"
                                 It stops at the first step that fails. Up to 200 steps and
                                 10 minutes
device <id> see                  print the whole screen again
device <id> shot [path]
device <id> logs [--last <duration>]   the opened app's logs, the last minute by default
device <id> perf                 the opened app's CPU, memory and janky frames
device <id> react [filter]       the opened dev build's React components, props and state
                                 [--port <n>] if Metro is not on 8081
device <id> record start         record the screen to a video
device <id> record stop [path]   stop and print the video's path
device <id> done
device trail                     saved sessions, newest first. Kept for 3 days, on this computer only
device trail <n>                 what session n did, step by step, and what came of each step
device trail <n> <step>          one step in full, with the screens before and after it
device trail on|off [android:<serial>]
                                 save sessions or not. Phones are off until turned on by serial
device update [version]          install the latest release, or the one named
device --version

An action prints what changed (+ new, - gone, ~ changed), or the whole screen when it is a new one.
Refs stay the same while the element does.

Add --json for machine-readable output.`

// command is one parsed invocation. verb is list, help, version, update, trail, trail on, trail off,
// use, done or a protocol operation.
type command struct {
	verb   string
	id     string
	json   bool
	target string
	owner  string
	keep   time.Duration
	wait   time.Duration
	// saved and step are the numbers given to trail, 0 for none.
	saved   int
	step    int
	request protocol.Request
}

func usageError(message string) error {
	return &session.Error{Code: "usage", Message: message}
}

// parse parses a call. A flow's lines go through parseWords, because they can have what only a flow takes.
func parse(args []string) (command, error) {
	parsed, err := parseWords(args)
	if err == nil && parsed.request.Contains && parsed.verb != "wait" {
		return parsed, usageError(fmt.Sprintf("%s takes a ref here. --contains works for it only in a flow: device <id> run <file>", parsed.verb))
	}
	if err == nil && parsed.request.Beside != "" {
		return parsed, usageError(fmt.Sprintf("%s takes a ref here. --beside works only in a flow: device <id> run <file>", parsed.verb))
	}
	return parsed, err
}

func parseWords(args []string) (command, error) {
	var parsed command
	var words []string
	var expect, owner, timeout, last, port, trace, keep, wait, gap string
	var frames, gone, contains bool
	var hasValue, waitFlag, beside string
	var hasExpect, hasOwner, hasTimeout, hasLast, hasPort, hasTrace, hasKeep, hasWait, hasGap bool
	for index := 0; index < len(args); index++ {
		argument := args[index]
		name, value, inline := strings.Cut(argument, "=")
		switch {
		case argument == "--":
			words = append(words, args[index+1:]...)
			index = len(args)
		case argument == "--json":
			parsed.json = true
		case argument == "--frames":
			frames = true
		case argument == "--gone":
			gone, waitFlag = true, name
		case argument == "--contains":
			contains, waitFlag = true, name
		case name == "--expect" || name == "--as" || name == "--timeout" || name == "--last" || name == "--port" || name == "--trace" || name == "--keep" || name == "--wait" || name == "--gap" || name == "--value" || name == "--beside":
			if !inline {
				if index+1 == len(args) {
					return parsed, usageError(name + " needs a value")
				}
				index++
				value = args[index]
			}
			if strings.TrimSpace(value) == "" {
				return parsed, usageError(name + " needs a value")
			}
			switch name {
			case "--as":
				owner, hasOwner = value, true
			case "--timeout":
				timeout, hasTimeout = value, true
			case "--last":
				last, hasLast = value, true
			case "--port":
				port, hasPort = value, true
			case "--trace":
				trace, hasTrace = value, true
			case "--keep":
				keep, hasKeep = value, true
			case "--wait":
				wait, hasWait = value, true
			case "--gap":
				gap, hasGap = value, true
			case "--value":
				hasValue, waitFlag = value, name
			case "--beside":
				if beside != "" {
					return parsed, usageError("--beside takes one text, and is there twice")
				}
				beside = value
			default:
				expect, hasExpect = value, true
			}
		case argument == "--help" || argument == "-h":
			return command{verb: "help"}, nil
		case argument == "--version" && len(args) == 1:
			return command{verb: "version"}, nil
		case strings.HasPrefix(argument, "--"):
			// The argument itself is left out of the message, because it could be text meant for a field.
			return parsed, usageError("unknown flag. Put -- before text that starts with --")
		default:
			words = append(words, argument)
		}
	}
	if hasGap && (len(words) < 2 || words[0] == "use" || words[1] != "taps") {
		return parsed, usageError("--gap is only supported for taps")
	}
	if beside != "" {
		called := len(words) > 1 && !slices.Contains([]string{"use", "update", trail.Name}, words[0])
		if !called || words[1] != "tap" && words[1] != "hold" && words[1] != "type" {
			return parsed, usageError("--beside is only supported for tap, hold and type in a flow. Put -- before text that starts with --")
		}
	}
	if waitFlag != "" {
		called := len(words) > 1 && !slices.Contains([]string{"use", "update", trail.Name}, words[0])
		partial := contains && !gone && hasValue == ""
		if !called || words[1] != "wait" && !(partial && (words[1] == "tap" || words[1] == "hold")) {
			only := " is only supported for wait. "
			if waitFlag == "--contains" {
				only = " is only supported for wait, and for tap and hold in a flow. "
			}
			return parsed, usageError(waitFlag + only + "Put -- before text that starts with --")
		}
	}
	if len(words) == 0 {
		parsed.verb = "list"
		if hasExpect || hasOwner || hasTimeout || hasLast || hasPort || frames || hasTrace || hasKeep || hasWait {
			return parsed, usageError(usage)
		}
		return parsed, nil
	}
	if words[0] == "help" {
		return command{verb: "help"}, nil
	}
	if words[0] == "update" {
		if len(words) > 2 || parsed.json || hasExpect || hasOwner || hasTimeout || hasLast || hasPort || frames || hasTrace || hasKeep || hasWait {
			return parsed, usageError("usage: device update [version]")
		}
		parsed.verb = "update"
		if len(words) == 2 {
			parsed.target = words[1]
		}
		return parsed, nil
	}
	if words[0] == trail.Name {
		if hasExpect || hasOwner || hasTimeout || hasLast || hasPort || frames || hasTrace || hasKeep || hasWait {
			return parsed, usageError(trailUsage)
		}
		return parseTrail(parsed, words[1:])
	}
	if words[0] == "use" {
		if len(words) != 2 || !hasOwner || hasExpect || hasTimeout || hasLast || hasPort || frames || hasTrace {
			return parsed, usageError("usage: device use ios|android --as <name> [--keep <duration>] [--wait <duration>]")
		}
		parsed.verb, parsed.target, parsed.owner = "use", words[1], owner
		if hasKeep {
			var err error
			if parsed.keep, err = session.ParseKeep(keep); err != nil {
				return parsed, err
			}
		}
		if hasWait {
			var err error
			if parsed.wait, err = session.ParseWait(wait); err != nil {
				return parsed, err
			}
		}
		return parsed, nil
	}
	if len(words) < 2 || hasOwner || hasKeep || hasWait {
		return parsed, usageError(usage)
	}
	parsed.id, parsed.verb = words[0], words[1]
	rest := words[2:]
	want := func(count int, form string) error {
		if len(rest) != count {
			return usageError("usage: device <id> " + form)
		}
		return nil
	}
	request := protocol.Request{Op: parsed.verb, Expect: expect, Beside: beside, Frames: frames, Trace: trace}
	var err error
	switch parsed.verb {
	case "open":
		if err = want(1, "open <app or link>"); err == nil {
			request.App = rest[0]
		}
	case "tap":
		if err = want(1, "tap <ref> [--expect <label>] [--frames] [--trace <file>]"); err == nil {
			request.Ref, request.Contains = rest[0], contains
		}
	case "type":
		if err = want(2, "type <ref> <text>"); err == nil {
			request.Ref, request.Text = rest[0], rest[1]
		}
	case "taps":
		request.Targets, request.Gap = rest, protocol.DefaultGap
		if len(rest) == 0 {
			err = usageError("usage: device <id> taps <ref or label>... [--gap <duration>] [--expect <label>]")
		}
		if err == nil && hasGap {
			var parseErr error
			// A gap of 0 is out of range, so the request's own check explains it.
			if request.Gap, parseErr = time.ParseDuration(gap); parseErr != nil {
				request.Gap = 0
			}
		}
		if err == nil {
			if invalid := request.Validate(); invalid != nil {
				err = usageError(invalid.Error())
			}
		}
	case "hold":
		if err = want(1, "hold <ref>"); err == nil {
			request.Ref, request.Contains = rest[0], contains
		}
	case "scroll":
		if err = want(1, "scroll up|down"); err == nil {
			request.Direction = rest[0]
		}
	case "swipe":
		switch len(rest) {
		case 1:
			request.Direction = rest[0]
		case 2:
			request.Direction, request.Ref = rest[0], rest[1]
		default:
			err = usageError("usage: device <id> swipe left|right|up|down [<ref>]")
		}
	case "relaunch", "stop":
		switch len(rest) {
		case 0:
		case 1:
			request.App = rest[0]
			if parsed.verb == "relaunch" {
				_, request.Link = protocol.Scheme(request.App)
			}
		default:
			form := " [app]"
			if parsed.verb == "relaunch" {
				form = " [app or link]"
			}
			err = usageError("usage: device <id> " + parsed.verb + form)
		}
	case "set":
		if err = want(2, "set appearance light|dark, or set text-size small|normal|large|accessibility"); err == nil {
			request.Setting, request.Value = rest[0], rest[1]
		}
	case "wait":
		if err = want(1, "wait <label> [--gone] [--contains] [--value <value>] [--timeout <seconds>]"); err == nil {
			request.Label, request.Timeout = rest[0], protocol.DefaultWait
			request.Gone, request.Contains, request.HasValue = gone, contains, hasValue
			if invalid := request.Validate(); invalid != nil {
				err = usageError(invalid.Error())
			}
		}
		if err == nil && hasTimeout {
			seconds, parseErr := strconv.ParseFloat(timeout, 64)
			request.Timeout = time.Duration(seconds * float64(time.Second))
			if parseErr != nil || !(seconds > 0) || request.Timeout > protocol.MaxWait {
				err = usageError(fmt.Sprintf("--timeout takes seconds, up to %.0f", protocol.MaxWait.Seconds()))
			}
		}
	case "logs":
		if err = want(0, "logs [--last <duration>]"); err == nil {
			request.Last = protocol.DefaultLogs
		}
		if err == nil && hasLast {
			var parseErr error
			request.Last, parseErr = time.ParseDuration(last)
			if parseErr != nil || request.Last < time.Second || request.Last > protocol.MaxLogs {
				err = usageError("--last takes a duration from 1s to 1h, such as 30s or 5m")
			}
		}
	case "react":
		switch {
		case len(rest) > 1:
			err = usageError("usage: device <id> react [filter] [--port <n>]")
		case len(rest) == 1:
			request.Filter = rest[0]
		}
		request.Port = defaultMetroPort
		if err == nil && hasPort {
			var parseErr error
			if request.Port, parseErr = strconv.Atoi(port); parseErr != nil || request.Port < 1 || request.Port > 65535 {
				err = usageError("--port takes Metro's port number")
			}
		}
	case "record":
		switch {
		case len(rest) == 1 && rest[0] == "start":
			request.Op = "record-start"
		case len(rest) == 1 && rest[0] == "stop":
			request.Op = "record-stop"
		case len(rest) == 2 && rest[0] == "stop":
			request.Op, request.Path = "record-stop", rest[1]
		default:
			err = usageError("usage: device <id> record start, or record stop [path]")
		}
	case "install":
		if err = want(1, "install <path>"); err == nil {
			request.Path = rest[0]
		}
	case "back", "home", "hide-keyboard", "see", "done", "perf":
		err = want(0, parsed.verb)
	case "run":
		if len(rest) != 1 {
			err = usageError(flowUsage)
		} else {
			parsed.target = rest[0]
		}
	case "shot":
		if len(rest) > 1 {
			err = usageError("usage: device <id> shot [path]")
		} else if len(rest) == 1 {
			request.Path = rest[0]
		}
	default:
		return parsed, usageError(usage)
	}
	if err == nil && hasExpect && parsed.verb != "tap" && parsed.verb != "taps" {
		err = usageError("--expect is only supported for tap and taps")
	}
	if err == nil && frames && parsed.verb != "tap" {
		err = usageError("--frames is only supported for tap")
	}
	if err == nil && hasTrace && parsed.verb != "tap" {
		err = usageError("--trace is only supported for tap")
	}
	if err == nil && hasTimeout && parsed.verb != "wait" {
		err = usageError("--timeout is only supported for wait")
	}
	if err == nil && hasLast && parsed.verb != "logs" {
		err = usageError("--last is only supported for logs")
	}
	if err == nil && hasPort && parsed.verb != "react" {
		err = usageError("--port is only supported for react")
	}
	parsed.request = request
	return parsed, err
}

func run(args []string, stdout, stderr io.Writer) int {
	parsed, err := parse(args)
	if err == nil {
		err = execute(parsed, stdout, stderr)
	}
	if err == nil {
		return 0
	}
	if errors.Is(err, errReported) {
		return exitFailed
	}
	code, message := "error", err.Error()
	var coded *session.Error
	if errors.As(err, &coded) {
		code = coded.Code
	}
	if slices.Contains(args, "--json") {
		writeJSON(stdout, protocol.Response{Failure: &protocol.Failure{Code: code, Message: message}})
	} else {
		fmt.Fprintln(stderr, message)
	}
	if coded != nil && coded.Exit != 0 {
		return coded.Exit
	}
	if code == "busy" {
		return exitBusy
	}
	return exitFailed
}

// errReported marks a failure that has already been printed.
var errReported = errors.New("failure already printed")

func execute(parsed command, stdout, stderr io.Writer) error {
	switch parsed.verb {
	case "help":
		fmt.Fprintln(stdout, usage)
		return nil
	case "version":
		fmt.Fprintln(stdout, update.Line(version.Version))
		return nil
	case "update":
		return selfUpdate(parsed.target, stdout, stderr)
	case trail.Name:
		return showTrail(parsed, stdout)
	case trailOn, trailOff:
		return switchTrail(parsed, stdout)
	case "list":
		reserved, err := session.List()
		if err != nil {
			return err
		}
		if parsed.json {
			if reserved == nil {
				reserved = []session.Status{}
			}
			return writeJSON(stdout, reserved)
		}
		if len(reserved) == 0 {
			fmt.Fprintln(stdout, "No devices are reserved.")
		}
		for _, status := range reserved {
			fmt.Fprintln(stdout, status.Describe(time.Now()))
		}
		if notice := newVersionNotice(); notice != "" {
			fmt.Fprintln(stderr, notice)
		}
		return nil
	case "use":
		if err := checkHost(runtime.GOOS, parsed.target); err != nil {
			return err
		}
		return reserve(parsed, stdout, stderr)
	case "done":
		device, err := session.Done(parsed.id)
		if err != nil {
			return err
		}
		if parsed.json {
			return writeJSON(stdout, map[string]string{"released": device})
		}
		fmt.Fprintln(stdout, "Released", device)
		return nil
	}
	request := parsed.request
	var err error
	switch {
	case request.Op == "run":
		request.Steps, err = readFlow(parsed.target, os.Stdin, time.Now())
	case request.Op == "shot":
		request.Path, err = outputPath(request.Path, "device-shot-", ".png", time.Now())
	case request.Op == "record-start":
		request.Path, err = outputPath("", "device-record-", ".mp4", time.Now())
	case (request.Op == "record-stop" || request.Op == "install") && request.Path != "":
		request.Path, err = filepath.Abs(request.Path)
	case request.Trace != "":
		request.Trace, err = filepath.Abs(request.Trace)
	}
	if err != nil {
		return err
	}
	response, err := session.Call(parsed.id, request)
	if err != nil {
		return err
	}
	finishFlow(&response, request.Steps)
	if notice := session.WaitingNotice(parsed.id); notice != "" {
		fmt.Fprintln(stderr, notice)
	}
	if parsed.json {
		if err := writeJSON(stdout, response); err != nil {
			return err
		}
	} else {
		if len(response.Components) > 0 {
			fmt.Fprint(stdout, protocol.ComponentLines(response.Components, response.Omitted, request.Filter != ""))
			return nil
		}
		printResponse(response, stdout, stderr)
	}
	if response.Failure != nil {
		return errReported
	}
	return nil
}

func reserve(parsed command, stdout, stderr io.Writer) error {
	ctx := context.Background()
	var id, device string
	var err error
	if parsed.wait == 0 {
		id, device, err = session.Use(parsed.target, parsed.owner, parsed.keep)
	} else {
		ctx = session.StopSignals()
		id, device, err = session.UseWhenFree(ctx, parsed.target, parsed.owner, parsed.keep, parsed.wait, func(line string) {
			fmt.Fprintln(stderr, line)
		})
	}
	if err != nil {
		return err
	}
	return session.Deliver(ctx, id, func() error {
		return printReserved(id, device, parsed.json, stdout, stderr)
	})
}

func printReserved(id, device string, asJSON bool, stdout, stderr io.Writer) error {
	if notice := session.TrailNotice(id); notice != "" {
		fmt.Fprintln(stderr, notice)
	}
	problem := session.Problem(id)
	if asJSON {
		reserved := map[string]string{"id": id, "device": device}
		if problem != "" {
			reserved["problem"] = problem
		}
		return writeJSON(stdout, reserved)
	}
	if problem != "" {
		fmt.Fprintln(stderr, problem)
	}
	_, err := fmt.Fprintln(stdout, id)
	return err
}

// checkHost refuses a target that this operating system can't drive.
func checkHost(goos, target string) error {
	platform, _, _ := strings.Cut(target, ":")
	if goos != "darwin" && strings.EqualFold(platform, "ios") {
		return &session.Error{Code: "unsupported", Message: "iOS simulators need a Mac. On Linux, use an Android emulator: device use android --as <name>"}
	}
	return nil
}

func selfUpdate(wanted string, stdout, stderr io.Writer) error {
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	updater := update.Updater{Base: update.Repository, Current: version.Version, Executable: executable, Out: stdout}
	if isTerminal(stderr) {
		updater.Progress = stderr
	}
	return updater.Run(ctx, wanted)
}

func isTerminal(out io.Writer) bool {
	file, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func newVersionNotice() string {
	cache, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return update.Notice(context.Background(), update.Repository, version.Version, filepath.Join(cache, "nidus-device", "update-check.json"), time.Now())
}

// outputPath makes the path absolute here, because the runner has its own working directory. With
// no path it is a new file in the temp folder.
func outputPath(path, prefix, extension string, now time.Time) (string, error) {
	if path == "" {
		return filepath.Join(os.TempDir(), prefix+now.Format("20060102-150405.000")+extension), nil
	}
	return filepath.Abs(path)
}

func printResponse(response protocol.Response, stdout, stderr io.Writer) {
	if response.Failure != nil {
		fmt.Fprintln(stderr, response.Failure.Message)
	}
	if response.Frames != nil {
		io.WriteString(stdout, response.Frames.Lines())
	}
	if response.Trace != nil {
		io.WriteString(stdout, response.Trace.Line())
	}
	if response.Taps != nil {
		io.WriteString(stdout, response.Taps.Line())
	}
	if response.Flow != nil {
		io.WriteString(stdout, flowLines(response.Flow))
	}
	if response.Failure != nil {
		if len(response.Elements) == 0 {
			return
		}
	}
	if response.Text != "" {
		fmt.Fprintln(stdout, response.Text)
		return
	}
	if response.Path != "" {
		// Only the path goes to stdout, for scripts that read it.
		if response.Note != "" {
			fmt.Fprintln(stderr, response.Note)
		}
		fmt.Fprintln(stdout, response.Path)
		return
	}
	io.WriteString(stdout, screenText(response.Result))
}

// screenText is the screen as it is printed: what changed, or the whole of it when the result has
// no changes or listing them would take more room.
func screenText(result protocol.Result) string {
	var whole strings.Builder
	if result.Note != "" {
		fmt.Fprintln(&whole, result.Note)
	}
	var keys []protocol.Element
	readable := false
	for _, element := range result.Elements {
		switch element.Key {
		case "":
			readable = true
			fmt.Fprintln(&whole, elementLine(element))
		case protocol.KeyPlain:
		default:
			keys = append(keys, element)
		}
	}
	if !readable {
		fmt.Fprintln(&whole, "(nothing readable on screen)")
	}
	if result.Keyboard != "" {
		fmt.Fprintln(&whole, keyboardLine(result.Keyboard))
	}
	for _, key := range keys {
		fmt.Fprintln(&whole, elementLine(key))
	}
	if result.Changes == nil {
		return whole.String()
	}
	if diff := changeLines(result); len(diff) <= whole.Len() {
		if result.Note != "" {
			return result.Note + "\n" + diff
		}
		return diff
	}
	if result.Changes.Keyboard == protocol.KeyboardClosed {
		fmt.Fprintln(&whole, keyboardLine(protocol.KeyboardClosed))
	}
	return whole.String()
}

func keyboardLine(shows string) string { return "keyboard: " + shows }

func changeLines(result protocol.Result) string {
	changes := result.Changes
	byRef := make(map[string]protocol.Element, len(result.Elements))
	for _, element := range result.Elements {
		byRef[element.Ref] = element
	}
	var out, keys strings.Builder
	for _, change := range changes.Changed {
		if element := byRef[change.Ref]; element.Key != protocol.KeyPlain {
			fmt.Fprintln(&out, "~ "+changedLine(change, element))
		}
	}
	for _, ref := range changes.Added {
		switch element := byRef[ref]; element.Key {
		case "":
			fmt.Fprintln(&out, "+ "+elementLine(element))
		case protocol.KeyPlain:
		default:
			fmt.Fprintln(&keys, "+ "+elementLine(element))
		}
	}
	for _, element := range changes.Removed {
		// A keyboard that closed took its keys with it.
		if element.Key == "" || element.Key != protocol.KeyPlain && changes.Keyboard != protocol.KeyboardClosed {
			fmt.Fprintln(&out, "- "+elementLine(element))
		}
	}
	if changes.Keyboard != "" {
		fmt.Fprintln(&out, keyboardLine(changes.Keyboard))
	}
	out.WriteString(keys.String())
	if out.Len() == 0 && !changes.Moved {
		return "no change\n"
	}
	moved := ""
	if changes.Moved {
		moved = "moved, "
	}
	fmt.Fprintf(&out, "  %s%d unchanged\n", moved, changes.Unchanged)
	return out.String()
}

func changedLine(before protocol.Change, now protocol.Element) string {
	line := now.Ref + "  " + now.Role
	switch {
	case before.Label != now.Label:
		line += fmt.Sprintf("  %q → %q", before.Label, now.Label)
	case now.Label != "":
		line += fmt.Sprintf("  %q", now.Label)
	case now.ID != "":
		line += "  #" + now.ID
	}
	was, wasSelected := state(now.Role, before.Value, before.Selected)
	value, selected := state(now.Role, now.Value, now.Selected)
	switch {
	case was == value:
		line += valueText(value)
	case isToggleState(was) && isToggleState(value):
		line += "  " + was + " → " + value
	default:
		line += fmt.Sprintf("  = %q → %q", was, value)
	}
	switch {
	case selected:
		line += "  selected"
	case wasSelected:
		line += "  not selected"
	}
	if now.Detail != "" {
		line += fmt.Sprintf("  (%q)", now.Detail)
	}
	return line
}

func isToggleState(value string) bool { return value == "on" || value == "off" }

func elementLine(element protocol.Element) string {
	line := element.Ref + "  " + element.Role
	switch {
	case element.Label != "":
		line += fmt.Sprintf("  %q", element.Label)
	case element.ID != "":
		line += "  #" + element.ID
	}
	value, selected := state(element.Role, element.Value, element.Selected)
	line += valueText(value)
	if selected {
		line += "  selected"
	}
	if element.Detail != "" {
		line += fmt.Sprintf("  (%q)", element.Detail)
	}
	return line
}

// state splits what an element reads into its value and whether it is selected. The open tab says
// so in its value, the only place an older runner puts it.
func state(role, value string, selected bool) (string, bool) {
	if role == "tab" && value == "selected" {
		return "", true
	}
	return value, selected
}

func valueText(value string) string {
	if value == "" {
		return ""
	}
	return fmt.Sprintf("  = %q", value)
}

func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
