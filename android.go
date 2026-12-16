package main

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
)

const (
	maxUIXML             = 4 << 20
	maxAndroidScreenshot = 32 << 20
)

var androidPackageName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)

type androidBackend struct {
	serial string
	lock   *os.File
	helper *androidHelper
}

func newAndroid(device string, lock *os.File) (backend, error) {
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

func (a *androidBackend) Call(ctx context.Context, r Request) (Result, error) {
	switch r.Op {
	case "open":
		if !androidPackageName.MatchString(r.App) {
			return Result{}, errors.New("open requires a package name")
		}
		_, err := a.run(ctx, "shell", "monkey", "-p", r.App, "-c", "android.intent.category.LAUNCHER", "1")
		return Result{}, err
	case "tap":
		if r.X < 0 || r.Y < 0 {
			return Result{}, errors.New("tap coordinates must be non-negative")
		}
		if !a.helper.alive() {
			return Result{}, a.helper.stoppedError()
		}
		_, err := a.run(ctx, "shell", "input", "tap", strconv.Itoa(r.X), strconv.Itoa(r.Y))
		return Result{}, err
	case "fill":
		return Result{}, fmt.Errorf("%w: Android fill cannot reliably replace existing text", errUnsupported)
	case "back":
		if !a.helper.alive() {
			return Result{}, a.helper.stoppedError()
		}
		_, err := a.run(ctx, "shell", "input", "keyevent", "4")
		return Result{}, err
	case "screenshot":
		if r.Path == "" {
			return Result{}, errors.New("screenshot requires a path")
		}
		return a.screenshot(ctx, r.Path)
	case "snapshot":
		return a.snapshot(ctx)
	default:
		return Result{}, fmt.Errorf("unsupported Android operation %q", r.Op)
	}
}

func (a *androidBackend) screenshot(ctx context.Context, path string) (Result, error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".nidus-screenshot-*.png")
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	if err := a.runTo(ctx, file, maxAndroidScreenshot, "exec-out", "screencap", "-p"); err != nil {
		return Result{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return Result{}, err
	}
	if _, err := png.DecodeConfig(file); err != nil {
		return Result{}, fmt.Errorf("invalid Android screenshot: %w", err)
	}
	if err := file.Close(); err != nil {
		return Result{}, err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return Result{}, err
	}
	return Result{Path: path}, nil
}

func (a *androidBackend) snapshot(ctx context.Context) (Result, error) {
	b, err := a.helper.snapshot(ctx)
	if err != nil {
		return Result{}, err
	}
	els, err := parseAndroidXML(b)
	if err != nil {
		return Result{}, errors.New("Android UI tree is unusable")
	}
	if len(els) == 0 {
		return Result{}, errors.New("Android UI tree has no usable elements")
	}
	return Result{Elements: els, FrameUnit: "px"}, nil
}

func parseAndroidXML(data []byte) ([]Element, error) {
	var out []Element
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
		out = append(out, Element{Label: label, ID: attrs["resource-id"], Role: role, X: x1, Y: y1, Width: x2 - x1, Height: y2 - y1})
	}
	return out, nil
}
