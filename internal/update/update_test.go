package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func hostAsset(version string) string { return assetFor(version, runtime.GOOS, nativeArch()) }

const oldBinary = "#!/bin/sh\necho device 0.2.0\n"

func script(version string) string { return "#!/bin/sh\necho device " + version + "\n" }

func pack(t *testing.T, contents string) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	if err := archive.WriteHeader(&tar.Header{Name: "device", Mode: 0755, Size: int64(len(contents)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write([]byte(contents)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

type fakeRelease struct {
	archive  []byte
	checksum string
	truncate bool
}

func release(t *testing.T, contents string) fakeRelease {
	data := pack(t, contents)
	return fakeRelease{archive: data, checksum: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func serve(t *testing.T, latest string, releases map[string]fakeRelease) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/latest" {
			target := "/releases"
			if latest != "" {
				target = "/releases/tag/v" + latest
			}
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		for version, published := range releases {
			switch r.URL.Path {
			case "/releases/download/v" + version + "/" + Checksums:
				fmt.Fprintf(w, "%s  %s\n", published.checksum, hostAsset(version))
				return
			case "/releases/download/v" + version + "/" + hostAsset(version):
				w.Header().Set("Content-Length", strconv.Itoa(len(published.archive)))
				if published.truncate {
					w.Write(published.archive[:len(published.archive)/2])
					w.(http.Flusher).Flush()
					panic(http.ErrAbortHandler)
				}
				w.Write(published.archive)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestRun(t *testing.T) {
	bad := release(t, script("0.3.0"))
	bad.checksum = strings.Repeat("0", 64)
	cut := release(t, script("0.3.0"))
	cut.truncate = true
	garbage := []byte("not gzip")
	tests := []struct {
		name      string
		current   string
		wanted    string
		latest    string
		releases  map[string]fakeRelease
		installed string
		out, err  string
	}{
		{name: "latest", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": release(t, script("0.3.0"))}, installed: script("0.3.0"), out: "Updated device 0.2.0 -> 0.3.0"},
		{name: "named", wanted: "0.4.1", releases: map[string]fakeRelease{"0.4.1": release(t, script("0.4.1"))}, installed: script("0.4.1"), out: "Updated device 0.2.0 -> 0.4.1"},
		{name: "downgrade by name", wanted: "v0.1.0", releases: map[string]fakeRelease{"0.1.0": release(t, script("0.1.0"))}, installed: script("0.1.0"), out: "Updated device 0.2.0 -> 0.1.0"},
		{name: "latest never downgrades", latest: "0.1.0", releases: map[string]fakeRelease{"0.1.0": release(t, script("0.1.0"))}, out: "newer than the latest release"},
		{name: "up to date", latest: "0.2.0", out: "device 0.2.0 is up to date."},
		{name: "already installed", wanted: "0.2.0", out: "already installed"},
		{name: "bad checksum", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": bad}, err: "doesn't match its checksum"},
		{name: "interrupted download", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": cut}, err: "didn't finish"},
		{name: "not an archive", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": {archive: garbage, checksum: fmt.Sprintf("%x", sha256.Sum256(garbage))}}, err: "Couldn't unpack"},
		{name: "binary that fails", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": release(t, "#!/bin/sh\nexit 1\n")}, err: "doesn't run"},
		{name: "binary that can't start", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": release(t, "\x00\x01broken")}, err: "doesn't run"},
		{name: "binary of another version", latest: "0.3.0", releases: map[string]fakeRelease{"0.3.0": release(t, script("0.2.9"))}, err: "doesn't run"},
		{name: "no such version", wanted: "9.9.9", err: "There is no device 9.9.9 release."},
		{name: "not a version", wanted: "../../x", err: "isn't a version"},
		{name: "no releases", err: "no release to update to"},
		{name: "source build", current: "dev", err: "built from source"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			executable := filepath.Join(directory, "device")
			if err := os.WriteFile(executable, []byte(oldBinary), 0755); err != nil {
				t.Fatal(err)
			}
			current := test.current
			if current == "" {
				current = "0.2.0"
			}
			var out bytes.Buffer
			err := Updater{Base: serve(t, test.latest, test.releases), Current: current, Executable: executable, Out: &out}.Run(context.Background(), test.wanted)
			if test.err == "" && err != nil || test.err != "" && (err == nil || !strings.Contains(err.Error(), test.err)) {
				t.Fatalf("error = %v, want %q", err, test.err)
			}
			if !strings.Contains(out.String(), test.out) {
				t.Errorf("output = %q, want %q", out.String(), test.out)
			}
			want := test.installed
			if want == "" {
				want = oldBinary
			}
			if data, err := os.ReadFile(executable); err != nil || string(data) != want {
				t.Errorf("installed %q (%v), want %q", data, err, want)
			}
			entries, err := os.ReadDir(directory)
			if err != nil || len(entries) != 1 {
				t.Errorf("files left next to the binary: %v (%v)", entries, err)
			}
		})
	}
}

func TestProgressOnlyWhenAsked(t *testing.T) {
	base := serve(t, "0.3.0", map[string]fakeRelease{"0.3.0": release(t, script("0.3.0"))})
	for _, show := range []bool{false, true} {
		executable := filepath.Join(t.TempDir(), "device")
		if err := os.WriteFile(executable, []byte(oldBinary), 0755); err != nil {
			t.Fatal(err)
		}
		var out, line bytes.Buffer
		updater := Updater{Base: base, Current: "0.2.0", Executable: executable, Out: &out}
		if show {
			updater.Progress = &line
		}
		if err := updater.Run(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
		if out.String() != "Updated device 0.2.0 -> 0.3.0\n" {
			t.Errorf("output = %q", out.String())
		}
		if show != strings.Contains(line.String(), "Downloading device 0.3.0") {
			t.Errorf("show %v, progress %q", show, line.String())
		}
	}
}

func TestNewer(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{{"0.1.1", "0.1.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "1.0.0", false}, {"0.1.0", "0.2.0", false}, {"dev", "0.1.0", false}} {
		if Newer(test.a, test.b) != test.want {
			t.Errorf("Newer(%s, %s) != %v", test.a, test.b, test.want)
		}
	}
}

func TestNotice(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "/releases/tag/v0.3.0", http.StatusFound)
	}))
	defer server.Close()
	cache := filepath.Join(t.TempDir(), "state", "update-check.json")
	now := time.Now()
	ctx := context.Background()
	want := "device 0.3.0 is available. Run: device update"
	if got := Notice(ctx, server.URL, "0.2.0", cache, now); got != want || requests.Load() != 1 {
		t.Fatalf("first: %q after %d requests", got, requests.Load())
	}
	if got := Notice(ctx, server.URL, "0.2.0", cache, now.Add(23*time.Hour)); got != want || requests.Load() != 1 {
		t.Fatalf("same day: %q after %d requests", got, requests.Load())
	}
	if got := Notice(ctx, server.URL, "0.3.0", cache, now.Add(23*time.Hour)); got != "" {
		t.Fatalf("after updating: %q", got)
	}
	Notice(ctx, server.URL, "0.2.0", cache, now.Add(25*time.Hour))
	if requests.Load() != 2 {
		t.Fatalf("next day: %d requests", requests.Load())
	}
	Notice(ctx, server.URL, "dev", cache, now.Add(72*time.Hour))
	if requests.Load() != 2 {
		t.Fatal("a source build checked for updates")
	}
}

func TestNoticeOffline(t *testing.T) {
	release := make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
		<-release
	}))
	defer server.Close()
	defer close(release)
	cache := filepath.Join(t.TempDir(), "update-check.json")
	now := time.Now()
	started := time.Now()
	if got := Notice(context.Background(), server.URL, "0.2.0", cache, now); got != "" {
		t.Fatalf("hung server: %q", got)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("waited %s", time.Since(started))
	}
	Notice(context.Background(), server.URL, "0.2.0", cache, now.Add(time.Hour))
	if requests.Load() != 1 {
		t.Fatalf("a failed check was retried the same day: %d requests", requests.Load())
	}
}

func TestAssetFor(t *testing.T) {
	for _, test := range []struct{ goos, goarch, want string }{
		{"darwin", "arm64", "device_0.5.0_darwin_arm64.tar.gz"},
		{"darwin", "amd64", "device_0.5.0_darwin_amd64.tar.gz"},
		{"linux", "amd64", "device_0.5.0_linux_amd64.tar.gz"},
		{"linux", "arm64", "device_0.5.0_linux_arm64.tar.gz"},
	} {
		if got := assetFor("0.5.0", test.goos, test.goarch); got != test.want {
			t.Errorf("assetFor(%s, %s) = %s, want %s", test.goos, test.goarch, got, test.want)
		}
	}
}

func TestPicksTheAssetOfThePlatform(t *testing.T) {
	all := []string{"device_0.5.0_darwin_amd64.tar.gz", "device_0.5.0_darwin_arm64.tar.gz", "device_0.5.0_linux_amd64.tar.gz", "device_0.5.0_linux_arm64.tar.gz"}
	for _, test := range []struct {
		name, goos, goarch string
		listed             []string
		want, err          string
	}{
		{name: "Apple silicon", goos: "darwin", goarch: "arm64", listed: all, want: all[1]},
		{name: "Intel Mac", goos: "darwin", goarch: "amd64", listed: all, want: all[0]},
		{name: "Linux arm64", goos: "linux", goarch: "arm64", listed: all, want: all[3]},
		{name: "release with the old names", goos: "darwin", goarch: "arm64", listed: []string{"device-macos.tar.gz"}, err: "The device 0.5.0 release has no build for darwin arm64. Nothing was changed."},
	} {
		t.Run(test.name, func(t *testing.T) {
			packed := pack(t, script("0.5.0"))
			var downloaded string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				name, _ := strings.CutPrefix(r.URL.Path, "/releases/download/v0.5.0/")
				switch {
				case name == Checksums:
					for _, asset := range test.listed {
						fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(packed), asset)
					}
				case slices.Contains(test.listed, name):
					downloaded = name
					w.Write(packed)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			executable := filepath.Join(t.TempDir(), "device")
			if err := os.WriteFile(executable, []byte(oldBinary), 0755); err != nil {
				t.Fatal(err)
			}
			updater := Updater{Base: server.URL, Current: "0.2.0", Executable: executable, Out: io.Discard, OS: test.goos, Arch: test.goarch}
			err := updater.Run(context.Background(), "0.5.0")
			server.Close()
			if test.err != "" {
				if err == nil || err.Error() != test.err {
					t.Fatalf("err = %v, want %s", err, test.err)
				}
				return
			}
			if err != nil || downloaded != test.want {
				t.Fatalf("downloaded %q, want %s (%v)", downloaded, test.want, err)
			}
		})
	}
}

func TestHomebrewInstallIsLeftAlone(t *testing.T) {
	var asked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Store(true) }))
	defer server.Close()
	directory := filepath.Join(t.TempDir(), "Cellar", "device", "0.2.0", "bin")
	if err := os.MkdirAll(directory, 0755); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(directory, "device")
	if err := os.WriteFile(executable, []byte(oldBinary), 0755); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"", "0.1.0"} {
		err := Updater{Base: server.URL, Current: "0.2.0", Executable: executable, Out: io.Discard}.Run(context.Background(), wanted)
		if err == nil || !strings.Contains(err.Error(), "brew upgrade device") {
			t.Fatalf("update %q: %v", wanted, err)
		}
	}
	if data, _ := os.ReadFile(executable); string(data) != oldBinary || asked.Load() {
		t.Fatal("a Homebrew install was touched or the server was asked")
	}
	if fromHomebrew("/Users/x/CellarDoor/bin/device") || !fromHomebrew("/opt/homebrew/Cellar/device/1.0.0/bin/device") {
		t.Fatal("Cellar detection is wrong")
	}
}
