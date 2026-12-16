package ios

import (
	"testing"
	"time"
)

func TestAppPID(t *testing.T) {
	listed := "PID\tStatus\tLabel\n812\t0\tUIKitApplication:com.example.app.debug[1a2b][rb-legacy]\n934\t0\tUIKitApplication:com.example.app[3c4d][rb-legacy]\n-\t0\tUIKitApplication:com.example.idle[5e6f][rb-legacy]\n"
	for bundle, want := range map[string]string{"com.example.app": "934", "com.example.idle": "", "com.example": ""} {
		if got := appPID(listed, bundle); got != want {
			t.Errorf("appPID(%s) = %q, want %q", bundle, got, want)
		}
	}
}

func TestParseStat(t *testing.T) {
	got, ok := parseStat(" 46080   2:03.45\n")
	if !ok || got.residentKB != 46080 || got.cpu != 2*time.Minute+3450*time.Millisecond {
		t.Fatalf("got %+v, %v", got, ok)
	}
	if _, ok := parseStat(""); ok {
		t.Fatal("empty output was read as a measurement")
	}
}
