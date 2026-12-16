package android

import "testing"

func TestSystemDialogIsMarked(t *testing.T) {
	tree := `<node class="android.widget.FrameLayout" bounds="[0,0][1000,2000]">
<node text="Allow Example to send you notifications?" class="android.widget.TextView" bounds="[100,800][900,900]"/>
<node text="Allow" class="android.widget.Button" takes="true" bounds="[100,1000][900,1100]"/>
</node>`
	marked, err := parseAndroidXML([]byte(`<hierarchy rotation="0" system-dialog="true">` + tree + `</hierarchy>`))
	if err != nil {
		t.Fatal(err)
	}
	first := marked[0]
	if first.Role != "system-dialog" || first.Label != "Allow Example to send you notifications?" || first.Blocks || first.Order != 0 {
		t.Fatalf("first element = %+v", first)
	}
	if first.X != 100 || first.Y != 800 || first.Width != 800 || first.Height != 300 {
		t.Fatalf("frame = %+v", first)
	}
	plain, err := parseAndroidXML([]byte(`<hierarchy rotation="0">` + tree + `</hierarchy>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, element := range plain {
		if element.Role == "system-dialog" {
			t.Fatalf("an app screen was marked as a system dialog: %+v", element)
		}
	}
}
