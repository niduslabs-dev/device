package android

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestAndroidScreenshotPublishesOnlyPNG(t *testing.T) {
	dir := t.TempDir()
	adb := `#!/bin/sh
[ "$*" = "start-server" ] && exit 0
[ "$*" = "-s emulator-5554 exec-out screencap -p" ] || exit 1
/bin/cat "$NIDUS_TEST_SCREENSHOT"
`
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(adb), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	source := filepath.Join(dir, "source")
	t.Setenv("NIDUS_TEST_SCREENSHOT", source)
	path := filepath.Join(dir, "target.png")

	original := []byte("existing screenshot")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("screencap failed"), 0600); err != nil {
		t.Fatal(err)
	}
	backend := androidBackend{serial: "emulator-5554"}
	request := protocol.Command{Op: "screenshot", Path: path}
	if _, err := backend.Call(context.Background(), request); err == nil {
		t.Fatal("invalid screenshot was accepted")
	}
	result, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(result, original) {
		t.Fatalf("existing screenshot changed: %q, %v", result, err)
	}

	var valid bytes.Buffer
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, valid.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	capture, err := backend.Call(context.Background(), request)
	if err != nil || capture.Path != path {
		t.Fatalf("screenshot path is %q: %v", capture.Path, err)
	}
	result, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(result, valid.Bytes()) {
		t.Fatalf("screenshot bytes did not match: %v", err)
	}
	temp, err := filepath.Glob(filepath.Join(dir, ".nidus-screenshot-*"))
	if err != nil || len(temp) != 0 {
		t.Fatalf("temporary screenshots: %v, %v", temp, err)
	}
}

func TestAndroidTreeFollowsDrawingOrder(t *testing.T) {
	elements, err := parseAndroidXML([]byte(`<hierarchy>
<node class="Frame" drawing-order="0" bounds="[0,0][100,100]">
<node class="Button" content-desc="Floating" takes="true" drawing-order="2" bounds="[0,0][10,10]"><node class="TextView" text="Add" drawing-order="1" bounds="[0,0][10,10]"></node></node>
<node class="Button" content-desc="Row" takes="true" drawing-order="1" bounds="[0,0][100,10]"></node>
</node>
<node class="keyboard" bounds="[0,60][100,100]"/>
</hierarchy>`))
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.Element{
		{Role: "Frame", Order: 2, End: 5, Width: 100, Height: 100},
		{Role: "Button", Label: "Floating", Blocks: true, Order: 4, End: 5, Width: 10, Height: 10},
		{Role: "TextView", Label: "Add", Order: 5, End: 5, Width: 10, Height: 10},
		{Role: "Button", Label: "Row", Blocks: true, Order: 3, End: 3, Width: 100, Height: 10},
		{Role: "keyboard", Order: 6, End: 6, Y: 60, Width: 100, Height: 40},
	}
	if !slices.Equal(elements, want) {
		t.Fatalf("got  %+v\nwant %+v", elements, want)
	}
}

func TestAndroidFieldIsNamedByPlaceholder(t *testing.T) {
	for _, test := range []struct{ attrs, label, value string }{
		{`text="Search" hint="Search" showing-hint="true"`, "Search", ""},
		{`text="दाल ₹90" hint="Search"`, "Search", "दाल ₹90"},
		{`text="12" content-desc="Amount"`, "Amount", "12"},
	} {
		elements, err := parseAndroidXML([]byte(`<node class="android.widget.EditText" editable="true" ` + test.attrs + ` bounds="[0,0][10,10]"></node>`))
		if err != nil || len(elements) != 1 || elements[0].Label != test.label || elements[0].Value != test.value {
			t.Fatalf("%s: %+v, %v", test.attrs, elements, err)
		}
	}
}
