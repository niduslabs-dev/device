package ios

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var pack = flag.Bool("pack", false, "build the iOS runner into prebuilt/")

func TestPackPrebuiltRunner(t *testing.T) {
	if !*pack {
		t.Skip("run through build-runner.sh")
	}
	products := filepath.Join(t.TempDir(), "products")
	if err := buildRunner(products); err != nil {
		t.Fatal(err)
	}
	runs, err := filepath.Glob(filepath.Join(products, "*.xctestrun"))
	if err != nil || len(runs) != 1 {
		t.Fatalf("xctestrun files %v, %v", runs, err)
	}
	written, err := os.ReadFile(runs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, unexpected := withQuietSettings(written); len(unexpected) > 0 {
		t.Fatalf("this Xcode doesn't write %v as expected, so sessions may record the screen", unexpected)
	}
	old, err := filepath.Glob("prebuilt/runner-*.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range old {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	var archive bytes.Buffer
	if err := packRunner(products, &archive); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join("prebuilt", archiveName())
	if err := os.WriteFile(target, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s, %d KB", target, archive.Len()/1024)
}

func TestRunnerArchiveRoundTrip(t *testing.T) {
	source := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "App.app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "App.app", "binary"), []byte("exec"), 0700); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := packRunner(source, &archive); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := unpackRunner(archive.Bytes(), target); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(target, "App.app", "binary"))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("unpacked binary: %v, %v", info, err)
	}
}

func TestRunnerArchiveRejectsOutsidePaths(t *testing.T) {
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)
	if err := archive.WriteHeader(&tar.Header{Name: "../escape", Mode: 0600, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	archive.Close()
	compressed.Close()
	if err := unpackRunner(data.Bytes(), t.TempDir()); err == nil {
		t.Fatal("accepted a path outside the target")
	}
}

const xctestrunFixture = `<dict>
	<key>TestingEnvironmentVariables</key>
	<dict>
		<key>DYLD_FRAMEWORK_PATH</key>
		<string>__TESTROOT__/Debug-iphonesimulator:__PLATFORMS__/iPhoneSimulator.platform/Developer/Library/Frameworks</string>
		<key>DYLD_LIBRARY_PATH</key>
		<string>__TESTROOT__/Debug-iphonesimulator:__PLATFORMS__/iPhoneSimulator.platform/Developer/usr/lib</string>
		<key>__XPC_DYLD_LIBRARY_PATH</key>
		<string>__TESTROOT__/Debug-iphonesimulator</string>
	</dict>
	<key>UITargetAppEnvironmentVariables</key>
	<dict>
		<key>DYLD_FRAMEWORK_PATH</key>
		<string>__TESTROOT__/Debug-iphonesimulator</string>
		<key>DYLD_LIBRARY_PATH</key>
		<string>__TESTROOT__/Debug-iphonesimulator</string>
	</dict>
</dict>`

func TestFallbackSearchPaths(t *testing.T) {
	want := strings.Replace(xctestrunFixture, "<key>DYLD_FRAMEWORK_PATH</key>", "<key>DYLD_FALLBACK_FRAMEWORK_PATH</key>", 1)
	want = strings.Replace(want, "<key>DYLD_LIBRARY_PATH</key>", "<key>DYLD_FALLBACK_LIBRARY_PATH</key>", 1)
	got, ok := withFallbackSearchPaths([]byte(xctestrunFixture))
	if !ok || string(got) != want {
		t.Fatalf("rewritten %v:\n%s", ok, got)
	}
}

func TestFallbackSearchPathsLeaveUnexpectedFilesAlone(t *testing.T) {
	change := func(old, new string) string { return strings.Replace(xctestrunFixture, old, new, 1) }
	for name, input := range map[string]string{
		"empty":                   "",
		"binary plist":            "bplist00",
		"no testing environment":  change("TestingEnvironmentVariables", "OtherVariables"),
		"two test targets":        xctestrunFixture + xctestrunFixture,
		"no framework path":       change("DYLD_FRAMEWORK_PATH", "SOMETHING_ELSE"),
		"one directory":           change(":__PLATFORMS__/iPhoneSimulator.platform/Developer/usr/lib", ""),
		"three directories":       change("Developer/usr/lib</string>", "Developer/usr/lib:/more</string>"),
		"another platform":        change("iPhoneSimulator.platform", "Other.platform"),
		"fallback already in use": change("__XPC_DYLD_LIBRARY_PATH", "DYLD_FALLBACK_LIBRARY_PATH"),
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := withFallbackSearchPaths([]byte(input))
			if ok || string(got) != input {
				t.Fatalf("rewritten %v:\n%s", ok, got)
			}
		})
	}
}

const quietFixture = `<dict>
	<key>DiagnosticCollectionPolicy</key>
	<integer>1</integer>
	<key>PreferredScreenCaptureFormat</key>
	<string>screenRecording</string>
	<key>SystemAttachmentLifetime</key>
	<string>deleteOnSuccess</string>
	<key>TestingEnvironmentVariables</key>
	<dict>
		<key>A</key>
		<string>B</string>
	</dict>
	<key>UserAttachmentLifetime</key>
	<string>deleteOnSuccess</string>
</dict>`

const quietFixtureWant = `<dict>
	<key>DiagnosticCollectionPolicy</key>
	<integer>0</integer>
	<key>PreferredScreenCaptureFormat</key>
	<string>screenRecording</string>
	<key>SystemAttachmentLifetime</key>
	<string>keepNever</string>
	<key>TestingEnvironmentVariables</key>
	<dict>
		<key>A</key>
		<string>B</string>
	</dict>
	<key>UserAttachmentLifetime</key>
	<string>keepNever</string>
</dict>`

func TestQuietSettings(t *testing.T) {
	every := []string{"SystemAttachmentLifetime", "UserAttachmentLifetime", "DiagnosticCollectionPolicy"}
	const system = "<key>SystemAttachmentLifetime</key>\n\t<string>deleteOnSuccess</string>"
	const environment = "<key>TestingEnvironmentVariables</key>"
	replace := func(text, old, new string) string {
		if !strings.Contains(text, old) {
			t.Fatalf("the fixture has no %q", old)
		}
		return strings.Replace(text, old, new, 1)
	}
	wantWithout := replace(quietFixtureWant, "<key>SystemAttachmentLifetime</key>\n\t<string>keepNever</string>", "")
	for _, test := range []struct {
		name, input, want string
		unexpected        []string
	}{
		{"as Xcode writes it", quietFixture, quietFixtureWant, nil},
		{"already set", quietFixtureWant, quietFixtureWant, nil},
		{
			"key missing", replace(quietFixture, system, ""),
			replace(wantWithout, environment, "<key>SystemAttachmentLifetime</key><string>keepNever</string>"+environment),
			every[:1],
		},
		{
			"another type", replace(quietFixture, system, "<key>SystemAttachmentLifetime</key>\n\t<array/>"),
			replace(quietFixtureWant, "<string>keepNever</string>", "<array/>"),
			every[:1],
		},
		{"two test targets", quietFixture + quietFixture, quietFixture + quietFixture, every},
		{"no test target", "<dict/>", "<dict/>", every},
		{"binary plist", "bplist00", "bplist00", every},
		{"empty", "", "", every},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, unexpected := withQuietSettings([]byte(test.input))
			if string(got) != test.want || !slices.Equal(unexpected, test.unexpected) {
				t.Fatalf("unexpected %v:\n%s", unexpected, got)
			}
		})
	}
}

func TestPrepareXctestrunWithoutFallbackPathsIsStillQuiet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.xctestrun")
	if err := os.WriteFile(path, []byte(quietFixture), 0600); err != nil {
		t.Fatal(err)
	}
	rewritten, unexpected, err := prepareXctestrun(path, false)
	if err != nil || rewritten || len(unexpected) > 0 {
		t.Fatalf("rewritten %v, unexpected %v, %v", rewritten, unexpected, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != quietFixtureWant {
		t.Fatalf("%v:\n%s", err, got)
	}
}

func TestStartRunnerOrder(t *testing.T) {
	failed := errors.New("did not start")
	for _, test := range []struct {
		name         string
		embedded     bool
		unexpected   bool
		results      []error
		want         []bool
		cacheRemoved bool
	}{
		{name: "embedded starts", embedded: true, results: []error{nil}, want: []bool{true}},
		{name: "embedded fails", embedded: true, results: []error{failed, nil}, want: []bool{true, true}},
		{name: "embedded still alive", embedded: true, results: []error{errAttemptAlive}, want: []bool{true}},
		{name: "no archive", results: []error{nil}, want: []bool{true}},
		{name: "rewritten build fails", results: []error{failed, nil}, want: []bool{true, false}},
		{name: "rewritten build still alive", results: []error{errAttemptAlive}, want: []bool{true}},
		{name: "nothing starts", results: []error{failed, failed}, want: []bool{true, false}, cacheRemoved: true},
		{name: "unexpected xctestrun is not tried twice", unexpected: true, results: []error{failed}, want: []bool{true}, cacheRemoved: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			cached := t.TempDir()
			var embedded func(string) error
			if test.embedded {
				embedded = func(string) error { return nil }
			}
			var calls []bool
			err := startRunner(embedded, func() (string, error) { return cached, nil },
				func(_ func(string) error, fallbackPaths bool) (bool, error) {
					calls = append(calls, fallbackPaths)
					return fallbackPaths && !test.unexpected, test.results[len(calls)-1]
				})
			if !slices.Equal(calls, test.want) {
				t.Fatalf("attempts with fallback paths %v, want %v", calls, test.want)
			}
			if last := test.results[len(test.results)-1]; !errors.Is(err, last) {
				t.Fatalf("error %v, want %v", err, last)
			}
			_, statErr := os.Stat(cached)
			if removed := errors.Is(statErr, os.ErrNotExist); removed != test.cacheRemoved {
				t.Fatalf("cache removed %v", removed)
			}
		})
	}
}
