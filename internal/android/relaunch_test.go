package android

import "testing"

func TestPackageOfAResolvedLink(t *testing.T) {
	for resolved, want := range map[string]string{
		"priority=0 preferredOrder=0 match=0x208000 specificIndex=-1 isDefault=true\ncom.example.app/.MainActivity\n": "com.example.app",
		"android/com.android.internal.app.ResolverActivity\n":                                                         "",
		"": "",
	} {
		if got := packageOf([]byte(resolved)); got != want {
			t.Errorf("packageOf(%q) = %q, want %q", resolved, got, want)
		}
	}
}
