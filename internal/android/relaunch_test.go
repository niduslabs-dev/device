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

func TestUidOfTheNamedPackage(t *testing.T) {
	listed := []byte("package:com.example.app.debug uid:10234\npackage:com.example.app uid:10123\n")
	if got := uidOf(listed, "com.example.app"); got != "10123" {
		t.Fatalf("got %q", got)
	}
	if got := uidOf(listed, "com.example"); got != "" {
		t.Fatalf("got %q for a package that isn't listed", got)
	}
}
