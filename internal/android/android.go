package android

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/react"
	"niduslabs.dev/device/internal/recorder"
)

const (
	actionTimeout  = 10 * time.Second
	scrollDuration = 400 * time.Millisecond
	swipeDuration  = 250 * time.Millisecond
	// A swipe up or down with no points covers the middle half of the screen, clear of the edges
	// that open the notification shade, Home or the app switcher.
	verticalSwipeTop     = 25
	verticalSwipeBottom  = 75
	maxUIXML             = 4 << 20
	maxAndroidScreenshot = 32 << 20
)

var androidPackageName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)

type androidBackend struct {
	serial string
	// phone is set for anything that is not a local emulator.
	phone      bool
	lock       *os.File
	helper     *androidHelper
	recording  *recorder.Recording
	recordPath string
	// recordEnds is when the running recording reaches the device's own limit, if it has one.
	recordEnds time.Time
	// app is the package of the app opened in this session, when it is known.
	app string
	// restoreProblem is why settings an earlier session changed could not be put back at the start.
	restoreProblem error
}

// launched is the result of an open that started the app if it wasn't running.
func (a *androidBackend) launched(running bool) protocol.Result {
	if running {
		return protocol.Result{}
	}
	return protocol.Result{Launch: protocol.LaunchQuiet}
}

func (a *androidBackend) running(ctx context.Context, app string) bool {
	out, err := a.run(ctx, "shell", "pidof", app)
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

func New(device string, lock *os.File) (protocol.Backend, error) {
	if strings.TrimSpace(device) == "" || strings.ContainsAny(device, "\x00\r\n") {
		return nil, errors.New("invalid Android serial")
	}
	a := &androidBackend{serial: device, phone: !strings.HasPrefix(device, "emulator-"), lock: lock}
	ctx, cancel := context.WithTimeout(context.Background(), helperStartTimeout)
	defer cancel()
	if a.phone {
		if err := a.checkVersion(ctx); err != nil {
			return nil, err
		}
	}
	a.restoreProblem = a.restoreSettings()
	helper, err := a.startHelper(ctx)
	if err != nil {
		return nil, err
	}
	a.helper = helper
	return a, nil
}

func (a *androidBackend) Close() error {
	var recordErr error
	if a.recording != nil {
		_, recordErr = a.stopRecording()
		if recordErr != nil && a.phone && a.disconnected() {
			// The video can't be copied off an unplugged phone. The next session deletes it.
			recordErr = nil
		}
	}
	return errors.Join(recordErr, a.restoreSettings(), a.stopHelper(a.helper))
}

func (a *androidBackend) run(ctx context.Context, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := a.runTo(ctx, &out, maxUIXML, args...)
	return out.Bytes(), err
}

func (a *androidBackend) runTo(ctx context.Context, out io.Writer, limit int, args ...string) error {
	// The ADB server outlives this command, so it must not start as a child that holds the lock.
	start := exec.CommandContext(ctx, "adb", "start-server")
	start.WaitDelay = 2 * time.Second
	if err := start.Run(); err != nil {
		return fmt.Errorf("adb start-server: %w", err)
	}
	args = append([]string{"-s", a.serial}, args...)
	cmd := exec.CommandContext(ctx, "adb", args...)
	cmd.ExtraFiles = []*os.File{a.lock}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdout = &boundedOutput{writer: out, remaining: limit}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("adb %s: %w", args[2], err)
	}
	return nil
}

type boundedOutput struct {
	writer    io.Writer
	remaining int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.remaining {
		return 0, errors.New("ADB output exceeds size limit")
	}
	n, err := b.writer.Write(p)
	b.remaining -= n
	return n, err
}

func (a *androidBackend) Call(ctx context.Context, r protocol.Command) (protocol.Result, error) {
	if !a.phone {
		return a.call(ctx, r)
	}
	return a.callPhone(ctx, r)
}

func (a *androidBackend) call(ctx context.Context, r protocol.Command) (protocol.Result, error) {
	switch r.Op {
	case "open":
		if _, isURL := protocol.Scheme(r.App); isURL {
			return a.openURL(ctx, r.App)
		}
		if !androidPackageName.MatchString(r.App) {
			return protocol.Result{}, fmt.Errorf("%w: open takes a package name, such as com.android.settings", protocol.ErrNotSent)
		}
		if _, err := a.run(ctx, "shell", "pm", "path", r.App); err != nil {
			return protocol.Result{}, fmt.Errorf("%w: app %q is not installed on %s", protocol.ErrNotSent, r.App, a.serial)
		}
		running := a.running(ctx, r.App)
		err := a.launch(ctx, r.App)
		if err == nil {
			a.app = r.App
		}
		return a.launched(running), err
	case "relaunch":
		if _, isURL := protocol.Scheme(r.App); isURL {
			return a.relaunchURL(ctx, r.App)
		}
		return a.launched(false), a.relaunch(ctx, r.App)
	case "set":
		return protocol.Result{}, a.set(ctx, r.Setting, r.Value)
	case "stop":
		return a.stop(ctx, r.App)
	case "taps":
		return a.taps(ctx, r.Taps, r.Gap)
	case "hold":
		if r.X < 0 || r.Y < 0 {
			return protocol.Result{}, fmt.Errorf("%w: hold coordinates must be non-negative", protocol.ErrNotSent)
		}
		_, err := a.helper.input(ctx, fmt.Sprintf("hold %d %d", r.X, r.Y))
		return protocol.Result{}, err
	case "swipe":
		err := a.swipe(ctx, r)
		// What a pull starts, such as a refresh, can take a moment to show.
		return protocol.Result{Inert: err == nil && r.Direction != "down"}, err
	case "tap":
		if r.X < 0 || r.Y < 0 {
			return protocol.Result{}, fmt.Errorf("%w: tap coordinates must be non-negative", protocol.ErrNotSent)
		}
		if r.Frames || r.Trace != "" {
			return a.measuredTap(ctx, r)
		}
		answer, err := a.helper.input(ctx, fmt.Sprintf("tap %d %d", r.X, r.Y))
		return protocol.Result{Inert: string(answer) == "inert"}, err
	case "fill":
		if r.X < 0 || r.Y < 0 {
			return protocol.Result{}, fmt.Errorf("%w: field coordinates must be non-negative", protocol.ErrNotSent)
		}
		// The text goes over the helper's stdin, never in a command line.
		text := "-"
		if r.Text != "" {
			text = base64.StdEncoding.EncodeToString([]byte(r.Text))
		}
		_, err := a.helper.input(ctx, fmt.Sprintf("text %d %d %s", r.X, r.Y, text))
		return protocol.Result{}, err
	case "scroll":
		err := a.scroll(ctx, r)
		return protocol.Result{Inert: err == nil}, err
	case "back", "home":
		_, err := a.helper.input(ctx, r.Op)
		return protocol.Result{}, err
	case "hide-keyboard":
		_, err := a.helper.input(ctx, "hide-keyboard")
		return protocol.Result{}, err
	case "install":
		return a.install(ctx, r.Path)
	case "screenshot":
		return a.screenshot(ctx, r.Path)
	case "logs":
		return a.logs(ctx, r.Last)
	case "record-start":
		note, err := a.startRecording(ctx, r.Path)
		return protocol.Result{Note: note}, err
	case "record-stop":
		return a.stopRecording()
	case "perf":
		return a.perf(ctx)
	case "react":
		model, err := a.run(ctx, "shell", "getprop", "ro.product.model")
		if err != nil {
			return protocol.Result{}, fmt.Errorf("read the device's model: %w", err)
		}
		return react.Read(ctx, r.Port, a.app, strings.TrimSpace(string(model)), r.Filter)
	case "snapshot":
		return a.snapshot(ctx, r.Quick)
	default:
		return protocol.Result{}, fmt.Errorf("unsupported Android operation %q", r.Op)
	}
}

func (a *androidBackend) launch(ctx context.Context, app string) error {
	if a.phone {
		return a.launchPhone(ctx, app)
	}
	_, err := a.run(ctx, "shell", "monkey", "--pct-syskeys", "0", "-p", app, "-c", "android.intent.category.LAUNCHER", "1")
	return err
}

// appFor is the app that relaunch or stop is about: the one named, or the opened one.
func (a *androidBackend) appFor(ctx context.Context, op, app string) (string, error) {
	if app == "" {
		app = a.app
	}
	if app == "" {
		return "", fmt.Errorf("%w: open an app first, or name one: %s <package>", protocol.ErrNotSent, op)
	}
	if !androidPackageName.MatchString(app) {
		return "", fmt.Errorf("%w: %s takes a package name, such as com.android.settings", protocol.ErrNotSent, op)
	}
	if _, err := a.run(ctx, "shell", "pm", "path", app); err != nil {
		return "", fmt.Errorf("%w: app %q is not installed on %s", protocol.ErrNotSent, app, a.serial)
	}
	return app, nil
}

func (a *androidBackend) forceStop(ctx context.Context, app string) error {
	_, err := a.run(ctx, "shell", "am", "force-stop", app)
	return err
}

// stop closes an app and keeps its data. The opened app stays the one that relaunch and logs use.
func (a *androidBackend) stop(ctx context.Context, app string) (protocol.Result, error) {
	app, err := a.appFor(ctx, "stop", app)
	if err != nil {
		return protocol.Result{}, err
	}
	running := a.running(ctx, app)
	// Sent either way, because pidof doesn't find an app's processes with names of their own.
	if err := a.forceStop(ctx, app); err != nil {
		return protocol.Result{}, err
	}
	if !running {
		return protocol.Result{Text: app + " was not running"}, nil
	}
	return protocol.Result{Text: "Stopped " + app}, nil
}

func (a *androidBackend) relaunch(ctx context.Context, app string) error {
	app, err := a.appFor(ctx, "relaunch", app)
	if err != nil {
		return err
	}
	if err := a.forceStop(ctx, app); err != nil {
		return err
	}
	if err := a.launch(ctx, app); err != nil {
		return err
	}
	a.app = app
	return nil
}

func (a *androidBackend) swipe(ctx context.Context, r protocol.Command) error {
	x1, y1, x2, y2 := r.X, r.Y, r.X2, r.Y2
	duration := swipeDuration
	vertical := r.Direction == "up" || r.Direction == "down"
	if vertical {
		duration = scrollDuration
	}
	if x1 == 0 && x2 == 0 {
		width, height, err := a.size(ctx)
		if err != nil {
			return err
		}
		if vertical {
			x1, x2, y1, y2 = width/2, width/2, height*verticalSwipeBottom/100, height*verticalSwipeTop/100
		} else {
			x1, x2, y1, y2 = width*85/100, width*15/100, height/2, height/2
		}
		if r.Direction == "right" || r.Direction == "down" {
			x1, y1, x2, y2 = x2, y2, x1, y1
		}
	}
	_, err := a.helper.input(ctx, fmt.Sprintf("swipe %d %d %d %d %d", x1, y1, x2, y2, duration.Milliseconds()))
	return err
}

// logs reads what the opened app logged. It filters by the app's user id, which also finds lines
// from a process that has since crashed.
func (a *androidBackend) logs(ctx context.Context, last time.Duration) (protocol.Result, error) {
	if a.app == "" {
		return protocol.Result{}, errors.New("open an app first")
	}
	listed, err := a.run(ctx, "shell", "cmd", "package", "list", "packages", "-U", a.app)
	if err != nil {
		return protocol.Result{}, err
	}
	uid := uidOf(listed, a.app)
	if uid == "" {
		return protocol.Result{}, fmt.Errorf("app %q is not installed on %s", a.app, a.serial)
	}
	script := fmt.Sprintf("logcat -d -v time --uid=%s -T $(( $(date +%%s) - %d )).000 | tail -n 2000", uid, int(last.Seconds()))
	output, err := a.run(ctx, "shell", script)
	if err != nil {
		return protocol.Result{}, fmt.Errorf("read logcat: %w", err)
	}
	var lines []string
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.HasPrefix(line, "--------- ") {
			lines = append(lines, line)
		}
	}
	return protocol.Result{Text: strings.Join(lines, "\n")}, nil
}

func uidOf(listed []byte, app string) string {
	for _, line := range strings.Split(string(listed), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "package:"+app {
			if uid, found := strings.CutPrefix(fields[1], "uid:"); found {
				if _, err := strconv.Atoi(uid); err == nil {
					return uid
				}
			}
		}
	}
	return ""
}

// packageOf reads the package from resolve-activity's answer, whose last line is package/activity.
// It is empty when the system would ask which app to use.
func packageOf(resolved []byte) string {
	lines := strings.Fields(string(resolved))
	if len(lines) == 0 {
		return ""
	}
	name, _, found := strings.Cut(lines[len(lines)-1], "/")
	if !found || !androidPackageName.MatchString(name) {
		return ""
	}
	return name
}

// viewIntent is the intent for a link. adb joins its arguments into one command line for the device's shell.
func viewIntent(url string) string {
	return "-a android.intent.action.VIEW -d '" + strings.ReplaceAll(url, "'", `'\''`) + "'"
}

// startLink sends an intent for a link and checks that Android took it.
func (a *androidBackend) startLink(ctx context.Context, intent string) error {
	started, err := a.run(ctx, "shell", "am start "+intent+" 2>&1")
	if err != nil {
		return err
	}
	if bytes.Contains(started, []byte("Error")) {
		return errors.New("Android did not confirm that the link was opened")
	}
	return nil
}

// relaunchURL stops the opened app and starts it with a link. The link goes to that app only, also
// when others open such links.
func (a *androidBackend) relaunchURL(ctx context.Context, url string) (protocol.Result, error) {
	if a.app == "" {
		return protocol.Result{}, fmt.Errorf("%w: %s", protocol.ErrNotSent, protocol.NoAppForLink)
	}
	app, err := a.appFor(ctx, "relaunch", "")
	if err != nil {
		return protocol.Result{}, err
	}
	intent := viewIntent(url) + " -p " + app
	resolved, err := a.run(ctx, "shell", "cmd package resolve-activity --brief "+intent)
	if err != nil {
		return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	if packageOf(resolved) != app {
		return protocol.Result{}, fmt.Errorf("%w: %s, the app opened in this session, does not open that link", protocol.ErrNotSent, app)
	}
	if err := a.forceStop(ctx, app); err != nil {
		return protocol.Result{}, err
	}
	return a.launched(false), a.startLink(ctx, intent)
}

func (a *androidBackend) openURL(ctx context.Context, url string) (protocol.Result, error) {
	intent := viewIntent(url)
	resolved, err := a.run(ctx, "shell", "cmd package resolve-activity --brief "+intent)
	if err != nil {
		return protocol.Result{}, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	if bytes.Contains(resolved, []byte("No activity found")) {
		return protocol.Result{}, fmt.Errorf("%w: no app on %s opens that link", protocol.ErrNotSent, a.serial)
	}
	app := packageOf(resolved)
	running := app == "" || a.running(ctx, app)
	if err := a.startLink(ctx, intent); err != nil {
		return protocol.Result{}, err
	}
	a.app = app
	return a.launched(running), nil
}

// WaitChange returns at the next accessibility event, or after limit.
func (a *androidBackend) WaitChange(ctx context.Context, limit time.Duration) {
	a.helper.query(ctx, "wait "+strconv.FormatInt(limit.Milliseconds(), 10))
}

// size is the extent of what is on screen, in pixels.
func (a *androidBackend) size(ctx context.Context) (width, height int, err error) {
	screen, err := a.snapshot(ctx, false)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	for _, element := range screen.Elements {
		width, height = max(width, element.X+element.Width), max(height, element.Y+element.Height)
	}
	return width, height, nil
}

func (a *androidBackend) scroll(ctx context.Context, r protocol.Command) error {
	if r.X2 != 0 {
		_, err := a.helper.input(ctx, fmt.Sprintf("swipe %d %d %d %d %d", r.X, r.Y, r.X2, r.Y2, scrollDuration.Milliseconds()))
		return err
	}
	width, height, err := a.size(ctx)
	if err != nil {
		return err
	}
	from, to := height*7/10, height*3/10
	if r.Direction == "up" {
		from, to = to, from
	}
	_, err = a.helper.input(ctx, fmt.Sprintf("swipe %d %d %d %d %d", width/2, from, width/2, to, scrollDuration.Milliseconds()))
	return err
}

func (a *androidBackend) screenshot(ctx context.Context, path string) (protocol.Result, error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".nidus-screenshot-*.png")
	if err != nil {
		return protocol.Result{}, err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	if err := a.runTo(ctx, file, maxAndroidScreenshot, "exec-out", "screencap", "-p"); err != nil {
		return protocol.Result{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return protocol.Result{}, err
	}
	if _, err := png.DecodeConfig(file); err != nil {
		return protocol.Result{}, fmt.Errorf("invalid Android screenshot: %w", err)
	}
	if err := file.Close(); err != nil {
		return protocol.Result{}, err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return protocol.Result{}, err
	}
	return protocol.Result{Path: path}, nil
}

func (a *androidBackend) snapshot(ctx context.Context, quick bool) (protocol.Result, error) {
	request := "snapshot"
	if quick {
		request = "peek"
	}
	b, err := a.helper.query(ctx, request)
	if err != nil {
		return protocol.Result{}, err
	}
	els, err := parseAndroidXML(b)
	if err != nil {
		return protocol.Result{}, errors.New("Android UI tree is unusable")
	}
	if len(els) == 0 {
		return protocol.Result{}, errors.New("Android UI tree has no usable elements")
	}
	app, window := hierarchyWindow(b)
	return protocol.Result{Elements: els, FrameUnit: "px", Foreign: isForeign(b, a.app), App: app, Window: window}, nil
}

var hierarchyWindowAttribute = regexp.MustCompile(`^<hierarchy [^>]*\bwindow="([^"]*)"[^>]*>`)

// hierarchyWindow is the package and the accessibility window id of the window a screen was read from.
func hierarchyWindow(data []byte) (app, window string) {
	if match := hierarchyPackage.FindSubmatch(data); match != nil {
		app = string(match[1])
	}
	if match := hierarchyWindowAttribute.FindSubmatch(data); match != nil {
		window = string(match[1])
	}
	return app, window
}

var hierarchyPackage = regexp.MustCompile(`^<hierarchy [^>]*\bpackage="([^"]*)"[^>]*>`)

// isForeign reports whether a screen belongs to another package than app. System dialogs don't count.
func isForeign(data []byte, app string) bool {
	match := hierarchyPackage.FindSubmatch(data)
	if app == "" || match == nil || bytes.Contains(match[0], []byte(` system-dialog="true"`)) {
		return false
	}
	return string(match[1]) != app
}

// xmlNode is one node of the helper's tree while its paint order is worked out.
type xmlNode struct {
	// index is the node's place in the returned elements, or -1 if it isn't one.
	index    int
	drawing  int
	children []*xmlNode
}

func parseAndroidXML(data []byte) ([]protocol.Element, error) {
	var out []protocol.Element
	dec := xml.NewDecoder(bytes.NewReader(data))
	root := &xmlNode{index: -1}
	open := []*xmlNode{root}
	systemDialog := false
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		if end, ok := tok.(xml.EndElement); ok && end.Name.Local == "node" {
			open = open[:len(open)-1]
			continue
		}
		start, ok := tok.(xml.StartElement)
		if ok && start.Name.Local == "hierarchy" {
			for _, attr := range start.Attr {
				systemDialog = systemDialog || attr.Name.Local == "system-dialog" && attr.Value == "true"
			}
		}
		if !ok || start.Name.Local != "node" {
			continue
		}
		attrs := map[string]string{}
		for _, attr := range start.Attr {
			attrs[attr.Name.Local] = attr.Value
		}
		node := &xmlNode{index: -1}
		node.drawing, _ = strconv.Atoi(attrs["drawing-order"])
		parent := open[len(open)-1]
		parent.children = append(parent.children, node)
		open = append(open, node)
		if element, ok := androidElement(attrs); ok {
			node.index = len(out)
			out = append(out, element)
		}
	}
	paint := 0
	var number func(node *xmlNode)
	number = func(node *xmlNode) {
		paint++
		order := paint
		slices.SortStableFunc(node.children, func(a, b *xmlNode) int { return a.drawing - b.drawing })
		for _, child := range node.children {
			number(child)
		}
		if node.index >= 0 {
			out[node.index].Order, out[node.index].End = order, paint
		}
	}
	number(root)
	if systemDialog {
		out = markSystemDialog(out)
	}
	return out, nil
}

// markSystemDialog puts a line ahead of a system dialog's elements that says what it is, named by
// the dialog's first text.
func markSystemDialog(elements []protocol.Element) []protocol.Element {
	mark := protocol.Element{Role: "system-dialog", Label: "System dialog"}
	left, top, right, bottom := -1, -1, 0, 0
	named := false
	for _, element := range elements {
		if element.Label == "" || element.Width <= 0 || element.Height <= 0 {
			continue
		}
		if !named {
			mark.Label, named = element.Label, true
		}
		if left < 0 || element.X < left {
			left = element.X
		}
		if top < 0 || element.Y < top {
			top = element.Y
		}
		right, bottom = max(right, element.X+element.Width), max(bottom, element.Y+element.Height)
	}
	if !named {
		return elements
	}
	mark.X, mark.Y, mark.Width, mark.Height = left, top, right-left, bottom-top
	return append([]protocol.Element{mark}, elements...)
}

func androidElement(attrs map[string]string) (protocol.Element, bool) {
	bb := strings.FieldsFunc(attrs["bounds"], func(r rune) bool { return r == '[' || r == ']' || r == ',' })
	if len(bb) != 4 {
		return protocol.Element{}, false
	}
	var edges [4]int
	for index, text := range bb {
		value, err := strconv.Atoi(text)
		if err != nil {
			return protocol.Element{}, false
		}
		edges[index] = value
	}
	secret := attrs["password"] == "true"
	if attrs["password"] == "" && (attrs["editable"] == "true" || strings.Contains(attrs["class"], "EditText")) {
		// The helper always says it of a field, so this one could be a password.
		secret = true
	}
	label, value := attrs["content-desc"], ""
	switch {
	case attrs["editable"] == "true" || secret && strings.Contains(attrs["class"], "EditText"):
		// A password field that can't be edited still has its text here, never a name.
		// A field is named like on iOS: by its description or placeholder, with its text as the value.
		if label == "" {
			label = attrs["hint"]
		}
		if attrs["showing-hint"] != "true" {
			value = attrs["text"]
		}
	case label == "":
		label = attrs["text"]
	}
	role := attrs["class"]
	if checked := attrs["checked"]; checked != "" && !strings.Contains(role, "EditText") {
		value = map[string]string{"true": "on", "false": "off"}[checked]
	}
	selected := attrs["selected"] == "true"
	if attrs["tab"] == "true" {
		role, value = "tab", ""
		if selected {
			value = "selected"
		}
	}
	if label == "" && attrs["resource-id"] == "" && role == "" {
		return protocol.Element{}, false
	}
	return protocol.Element{
		Label: label, Value: value, Selected: selected, ID: attrs["resource-id"], Role: role, Blocks: attrs["takes"] == "true", Secret: secret,
		X: edges[0], Y: edges[1], Width: edges[2] - edges[0], Height: edges[3] - edges[1],
	}, true
}
