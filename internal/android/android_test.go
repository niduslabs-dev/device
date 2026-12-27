package android

import (
	"bytes"
	"context"
	"errors"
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

func TestAndroidPasswordFields(t *testing.T) {
	for _, test := range []struct {
		attrs  string
		secret bool
	}{
		{`class="android.widget.EditText" editable="true" password="true"`, true},
		{`class="android.widget.EditText" editable="true" password="false"`, false},
		{`class="android.widget.EditText" editable="true"`, true},
		{`class="android.widget.EditText"`, true},
		{`class="android.view.View" editable="true"`, true},
		{`class="android.widget.TextView" password="true"`, true},
		{`class="android.widget.TextView"`, false},
	} {
		elements, err := parseAndroidXML([]byte(`<node ` + test.attrs + ` text="x" bounds="[0,0][10,10]"/>`))
		if err != nil || len(elements) != 1 || elements[0].Secret != test.secret {
			t.Fatalf("%s: %+v, %v", test.attrs, elements, err)
		}
	}
}

// A password field that can't be edited once had its text as its label.
func TestAndroidPasswordTextIsNeverALabel(t *testing.T) {
	for attrs, label := range map[string]string{
		`password="true"`: "", `password="true" content-desc="PIN"`: "PIN", `editable="true" password="true" hint="PIN"`: "PIN", ``: "",
	} {
		elements, err := parseAndroidXML([]byte(`<node class="android.widget.EditText" text="plumvault" ` + attrs + ` bounds="[0,0][10,10]"/>`))
		if err != nil || len(elements) != 1 || elements[0].Label != label || elements[0].Value != "plumvault" || !elements[0].Secret {
			t.Errorf("%s: %+v, %v", attrs, elements, err)
		}
	}
	elements, err := parseAndroidXML([]byte(`<node class="android.widget.EditText" text="Fixed" password="false" bounds="[0,0][10,10]"/>`))
	if err != nil || elements[0].Label != "Fixed" {
		t.Errorf("an ordinary field: %+v, %v", elements, err)
	}
}

func TestAndroidOpensLinks(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "commands")
	adb := `#!/bin/sh
[ "$*" = "start-server" ] && exit 0
printf '%s\n' "$4" >>"` + log + `"
case "$4" in
*resolve-activity*nobody*) echo "No activity found" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(adb), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	backend := androidBackend{serial: "emulator-5554"}
	_, err := backend.Call(context.Background(), protocol.Command{Op: "open", App: "nobody://x"})
	if !errors.Is(err, protocol.ErrNotSent) {
		t.Fatalf("a link nothing opens: %v", err)
	}
	os.Remove(log)
	if _, err := backend.Call(context.Background(), protocol.Command{Op: "open", App: "splito://a?b=1&c=it's"}); err != nil {
		t.Fatal(err)
	}
	commands, _ := os.ReadFile(log)
	want := `cmd package resolve-activity --brief -a android.intent.action.VIEW -d 'splito://a?b=1&c=it'\''s'
am start -a android.intent.action.VIEW -d 'splito://a?b=1&c=it'\''s' 2>&1
`
	if string(commands) != want {
		t.Fatalf("got  %s\nwant %s", commands, want)
	}
}

func TestHierarchyWindow(t *testing.T) {
	tests := []struct{ xml, app, window string }{
		{`<hierarchy rotation="0" package="com.android.settings" window="412"><node/></hierarchy>`, "com.android.settings", "412"},
		{`<hierarchy rotation="0" package="android" window="7" system-dialog="true"><node/></hierarchy>`, "android", "7"},
		{`<hierarchy rotation="0" package="com.example.app"><node/></hierarchy>`, "com.example.app", ""},
		{`<hierarchy rotation="0"><node window="9"/></hierarchy>`, "", ""},
	}
	for _, test := range tests {
		if app, window := hierarchyWindow([]byte(test.xml)); app != test.app || window != test.window {
			t.Errorf("hierarchyWindow(%s) = %q, %q", test.xml, app, window)
		}
	}
}

func TestIsForeign(t *testing.T) {
	for _, test := range []struct {
		xml, app string
		want     bool
	}{
		{`<hierarchy rotation="0" package="com.example.launcher"><node/></hierarchy>`, "com.example.app", true},
		{`<hierarchy rotation="0" package="com.example.app"><node/></hierarchy>`, "com.example.app", false},
		{`<hierarchy rotation="0" package="android" system-dialog="true"><node/></hierarchy>`, "com.example.app", false},
		{`<hierarchy rotation="0" package="com.example.launcher"><node/></hierarchy>`, "", false},
		{`<hierarchy rotation="0"><node/></hierarchy>`, "com.example.app", false},
	} {
		if got := isForeign([]byte(test.xml), test.app); got != test.want {
			t.Errorf("isForeign(%s, %q) = %v", test.xml, test.app, got)
		}
	}
}

func TestTabsAreMarkedWithTheSelectedOne(t *testing.T) {
	elements, err := parseAndroidXML([]byte(`<hierarchy rotation="0">` +
		`<node class="android.widget.FrameLayout" content-desc="Friends" tab="true" bounds="[0,900][100,1000]"/>` +
		`<node class="android.widget.FrameLayout" content-desc="Groups" tab="true" selected="true" bounds="[100,900][200,1000]"/>` +
		`</hierarchy>`))
	if err != nil || len(elements) != 2 {
		t.Fatalf("%+v, %v", elements, err)
	}
	if elements[0].Role != "tab" || elements[0].Value != "" || elements[0].Selected ||
		elements[1].Role != "tab" || elements[1].Value != "selected" || !elements[1].Selected {
		t.Fatalf("elements: %+v", elements)
	}
}

func TestSelectionIsReadBesideTheValue(t *testing.T) {
	elements, err := parseAndroidXML([]byte(`<hierarchy rotation="0">` +
		`<node class="android.widget.Button" text="Everyone" selected="true" bounds="[0,0][100,100]"/>` +
		`<node class="android.widget.Button" text="To get" bounds="[0,100][100,200]"/>` +
		`<node class="android.widget.Switch" text="Sound" checked="false" selected="true" bounds="[0,200][100,300]"/>` +
		`<node class="android.widget.EditText" text="abc" editable="true" hint="Name" selected="true" bounds="[0,300][100,400]"/>` +
		`</hierarchy>`))
	if err != nil || len(elements) != 4 {
		t.Fatalf("%+v, %v", elements, err)
	}
	for index, want := range []struct {
		value    string
		selected bool
	}{{"", true}, {"", false}, {"off", true}, {"abc", true}} {
		if elements[index].Value != want.value || elements[index].Selected != want.selected {
			t.Errorf("%s: value %q, selected %v", elements[index].Label, elements[index].Value, elements[index].Selected)
		}
	}
}
