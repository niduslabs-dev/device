package android

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const (
	actionTimeout        = 10 * time.Second
	scrollDuration       = 400 * time.Millisecond
	maxUIXML             = 4 << 20
	maxAndroidScreenshot = 32 << 20
)

var androidPackageName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)

type androidBackend struct {
	serial string
	lock   *os.File
	helper *androidHelper
}

func New(device string, lock *os.File) (protocol.Backend, error) {
	if strings.TrimSpace(device) == "" || strings.ContainsAny(device, "\x00\r\n") {
		return nil, errors.New("invalid Android serial")
	}
	a := &androidBackend{serial: device, lock: lock}
	ctx, cancel := context.WithTimeout(context.Background(), helperStartTimeout)
	defer cancel()
	helper, err := a.startHelper(ctx)
	if err != nil {
		return nil, err
	}
	a.helper = helper
	return a, nil
}

func (a *androidBackend) Close() error { return a.stopHelper(a.helper) }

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
	switch r.Op {
	case "open":
		if !androidPackageName.MatchString(r.App) {
			return protocol.Result{}, fmt.Errorf("%w: open takes a package name, such as com.android.settings", protocol.ErrNotSent)
		}
		if _, err := a.run(ctx, "shell", "pm", "path", r.App); err != nil {
			return protocol.Result{}, fmt.Errorf("%w: app %q is not installed on %s", protocol.ErrNotSent, r.App, a.serial)
		}
		_, err := a.run(ctx, "shell", "monkey", "-p", r.App, "-c", "android.intent.category.LAUNCHER", "1")
		return protocol.Result{}, err
	case "tap":
		if r.X < 0 || r.Y < 0 {
			return protocol.Result{}, fmt.Errorf("%w: tap coordinates must be non-negative", protocol.ErrNotSent)
		}
		answer, err := a.helper.input(ctx, fmt.Sprintf("tap %d %d", r.X, r.Y))
		return protocol.Result{Inert: string(answer) == "inert"}, err
	case "fill":
		return protocol.Result{}, protocol.ErrUnsupported
	case "scroll":
		err := a.scroll(ctx, r.Direction)
		return protocol.Result{Inert: err == nil}, err
	case "back":
		_, err := a.helper.input(ctx, "back")
		return protocol.Result{}, err
	case "screenshot":
		return a.screenshot(ctx, r.Path)
	case "snapshot":
		return a.snapshot(ctx, r.Quick)
	default:
		return protocol.Result{}, fmt.Errorf("unsupported Android operation %q", r.Op)
	}
}

// WaitChange returns at the next accessibility event, or after limit.
func (a *androidBackend) WaitChange(ctx context.Context, limit time.Duration) {
	a.helper.query(ctx, "wait "+strconv.FormatInt(limit.Milliseconds(), 10))
}

func (a *androidBackend) scroll(ctx context.Context, direction string) error {
	screen, err := a.snapshot(ctx, false)
	if err != nil {
		return fmt.Errorf("%w: %w", protocol.ErrNotSent, err)
	}
	var width, height int
	for _, element := range screen.Elements {
		width, height = max(width, element.X+element.Width), max(height, element.Y+element.Height)
	}
	from, to := height*7/10, height*3/10
	if direction == "up" {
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
	return protocol.Result{Elements: els, FrameUnit: "px"}, nil
}

func parseAndroidXML(data []byte) ([]protocol.Element, error) {
	var out []protocol.Element
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "node" {
			continue
		}
		attrs := map[string]string{}
		for _, attr := range start.Attr {
			attrs[attr.Name.Local] = attr.Value
		}
		bb := strings.FieldsFunc(attrs["bounds"], func(r rune) bool { return r == '[' || r == ']' || r == ',' })
		if len(bb) != 4 {
			continue
		}
		x1, e1 := strconv.Atoi(bb[0])
		y1, e2 := strconv.Atoi(bb[1])
		x2, e3 := strconv.Atoi(bb[2])
		y2, e4 := strconv.Atoi(bb[3])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			continue
		}
		label := attrs["content-desc"]
		if label == "" {
			label = attrs["text"]
		}
		role := attrs["class"]
		if label == "" && attrs["resource-id"] == "" && role == "" {
			continue
		}
		out = append(out, protocol.Element{Label: label, ID: attrs["resource-id"], Role: role, X: x1, Y: y1, Width: x2 - x1, Height: y2 - y1})
	}
	return out, nil
}
