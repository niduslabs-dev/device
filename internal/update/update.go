// Package update replaces the running binary with a published release.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// Repository is where releases are published.
	Repository = "https://github.com/niduslabs-dev/device"
	// Checksums is the release asset with the SHA-256 of the other assets.
	Checksums = "checksums.txt"

	binaryName      = "device"
	requestTimeout  = 15 * time.Second
	downloadTimeout = 5 * time.Minute
	runTimeout      = 15 * time.Second
	maxArchiveBytes = 256 << 20
	maxListBytes    = 64 << 10
	progressEvery   = 100 * time.Millisecond
	megabyte        = 1e6
)

var versionPattern = regexp.MustCompile(`^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})$`)

var errNotFound = errors.New("not found")

// assetsFor names the release assets a platform can install, best first. They are the same in
// every release, except that older releases have only the universal macOS archive.
func assetsFor(goos, goarch string) []string {
	if goos != "darwin" {
		return []string{"device-" + goos + "-" + goarch + ".tar.gz"}
	}
	arch := goarch
	if arch == "amd64" {
		arch = "x86_64"
	}
	return []string{"device-macos-" + arch + ".tar.gz", "device-macos.tar.gz"}
}

// Updater installs a release over Executable.
type Updater struct {
	Base       string
	Current    string
	Executable string
	Out        io.Writer
	// Assets are the archives to look for in a release, best first. Nil means this machine's.
	Assets []string
	// Progress gets a line that rewrites itself while downloading. Nil shows none.
	Progress io.Writer
}

// Latest returns the version of the newest release, without the v.
func Latest(ctx context.Context, base string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, base+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return "", unreachable(err)
	}
	response.Body.Close()
	location, err := response.Location()
	if err != nil {
		return "", fmt.Errorf("Couldn't find the latest release (HTTP %d).", response.StatusCode)
	}
	directory, tag := path.Split(location.Path)
	version := strings.TrimPrefix(tag, "v")
	if !strings.HasSuffix(directory, "/releases/tag/") || !versionPattern.MatchString(version) {
		return "", errors.New("There is no release to update to yet.")
	}
	return version, nil
}

// Run installs the wanted version, or the latest release when wanted is empty.
// The binary at Executable is untouched unless the whole update succeeds.
func (u Updater) Run(ctx context.Context, wanted string) error {
	if fromHomebrew(u.Executable) {
		return errors.New("This device was installed with Homebrew. Update it with: brew upgrade device")
	}
	if !versionPattern.MatchString(u.Current) {
		return errors.New("This device was built from source. Update it with git pull and go build.")
	}
	version := strings.TrimPrefix(wanted, "v")
	if wanted == "" {
		lookup, cancel := context.WithTimeout(ctx, requestTimeout)
		latest, err := Latest(lookup, u.Base)
		cancel()
		if err != nil {
			return err
		}
		if Newer(u.Current, latest) {
			fmt.Fprintf(u.Out, "device %s is newer than the latest release, %s. To go back: device update %s\n", u.Current, latest, latest)
			return nil
		}
		version = latest
	} else if !versionPattern.MatchString(version) {
		return fmt.Errorf("%q isn't a version. Try: device update 1.2.3", wanted)
	}
	if version == u.Current {
		if wanted == "" {
			fmt.Fprintf(u.Out, "device %s is up to date.\n", version)
		} else {
			fmt.Fprintf(u.Out, "device %s is already installed.\n", version)
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	release := u.Base + "/releases/download/v" + version + "/"
	asset, want, err := u.checksum(ctx, release+Checksums)
	if errors.Is(err, errNotFound) {
		return fmt.Errorf("There is no device %s release.", version)
	}
	if err != nil {
		return err
	}

	// Both temporary files sit next to the binary, so the last step is a rename on one disk.
	directory := filepath.Dir(u.Executable)
	archive, err := os.CreateTemp(directory, ".device-update-*.tar.gz")
	if err != nil {
		return fmt.Errorf("Can't write to %s: %w", directory, err)
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	got, err := u.download(ctx, release+asset, asset, version, archive)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("The download doesn't match its checksum. Nothing was changed.")
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}

	binary, err := os.CreateTemp(directory, ".device-update-*")
	if err != nil {
		return fmt.Errorf("Can't write to %s: %w", directory, err)
	}
	defer os.Remove(binary.Name())
	if err := errors.Join(extract(archive, binary), binary.Chmod(0755), binary.Close()); err != nil {
		return fmt.Errorf("Couldn't unpack the download. Nothing was changed. (%w)", err)
	}
	if err := check(ctx, binary.Name(), version); err != nil {
		return fmt.Errorf("The downloaded device doesn't run. Nothing was changed. (%w)", err)
	}
	if err := ctx.Err(); err != nil {
		return interrupted(err)
	}
	if err := os.Rename(binary.Name(), u.Executable); err != nil {
		return fmt.Errorf("Couldn't replace %s: %w", u.Executable, err)
	}
	fmt.Fprintf(u.Out, "Updated device %s -> %s\n", u.Current, version)
	return nil
}

// fromHomebrew reports whether a binary, with symlinks resolved, is in a Homebrew Cellar.
func fromHomebrew(executable string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(executable), "/"), "Cellar")
}

func get(ctx context.Context, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, unreachable(err)
	}
	switch response.StatusCode {
	case http.StatusOK:
		return response, nil
	case http.StatusNotFound:
		response.Body.Close()
		return nil, errNotFound
	default:
		response.Body.Close()
		return nil, fmt.Errorf("GitHub answered HTTP %d. Try again in a minute.", response.StatusCode)
	}
}

// checksum picks the best asset the release lists, and returns it with its SHA-256.
func (u Updater) checksum(ctx context.Context, address string) (asset, sum string, err error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	response, err := get(ctx, address)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxListBytes))
	if err != nil {
		return "", "", interrupted(err)
	}
	listed := map[string]string{}
	for line := range strings.Lines(string(data)) {
		if fields := strings.Fields(line); len(fields) == 2 {
			listed[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
		}
	}
	assets := u.Assets
	if assets == nil {
		assets = assetsFor(runtime.GOOS, nativeArch())
	}
	for _, name := range assets {
		if sum, ok := listed[name]; ok {
			return name, sum, nil
		}
	}
	return "", "", fmt.Errorf("The release has no checksum for %s. Nothing was changed.", assets[len(assets)-1])
}

func (u Updater) download(ctx context.Context, address, asset, version string, into io.Writer) (string, error) {
	response, err := get(ctx, address)
	if errors.Is(err, errNotFound) {
		return "", fmt.Errorf("The device %s release has no %s.", version, asset)
	}
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	digest := sha256.New()
	writers := []io.Writer{into, digest}
	if u.Progress != nil {
		line := &progress{out: u.Progress, label: "Downloading device " + version, total: response.ContentLength}
		defer line.clear()
		writers = append(writers, line)
	}
	read, err := io.Copy(io.MultiWriter(writers...), io.LimitReader(response.Body, maxArchiveBytes))
	if err != nil {
		return "", interrupted(err)
	}
	if response.ContentLength >= 0 && read != response.ContentLength {
		return "", interrupted(io.ErrUnexpectedEOF)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func extract(archive io.Reader, into io.Writer) error {
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	files := tar.NewReader(compressed)
	for {
		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the archive has no %s", binaryName)
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeReg && path.Clean(header.Name) == binaryName {
			if header.Size > maxArchiveBytes {
				return errors.New("the binary is too large")
			}
			_, err := io.Copy(into, files)
			return err
		}
	}
}

func check(ctx context.Context, binary, version string) error {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "--version")
	command.WaitDelay = time.Second
	output, err := command.Output()
	if err != nil {
		return err
	}
	if got, want := strings.TrimSpace(string(output)), Line(version); got != want {
		return fmt.Errorf("it says %q, not %q", got, want)
	}
	return nil
}

// Line is what `device --version` prints for a version.
func Line(version string) string { return binaryName + " " + version }

func unreachable(err error) error {
	if errors.Is(err, context.Canceled) {
		return interrupted(err)
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	return fmt.Errorf("Couldn't reach GitHub. Check your connection. (%w)", err)
}

func interrupted(err error) error {
	return fmt.Errorf("The download didn't finish. Nothing was changed. (%w)", err)
}

// Newer reports whether release version a is higher than b. It is false unless both are X.Y.Z.
func Newer(a, b string) bool {
	left, right := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	if left == nil || right == nil {
		return false
	}
	for index := 1; index < len(left); index++ {
		l, _ := strconv.Atoi(left[index])
		r, _ := strconv.Atoi(right[index])
		if l != r {
			return l > r
		}
	}
	return false
}

type progress struct {
	out         io.Writer
	label       string
	total, done int64
	printed     time.Time
}

func (p *progress) Write(data []byte) (int, error) {
	p.done += int64(len(data))
	if now := time.Now(); now.Sub(p.printed) >= progressEvery {
		p.printed = now
		if p.total > 0 {
			fmt.Fprintf(p.out, "\r\x1b[K%s  %.1f of %.1f MB", p.label, float64(p.done)/megabyte, float64(p.total)/megabyte)
		} else {
			fmt.Fprintf(p.out, "\r\x1b[K%s  %.1f MB", p.label, float64(p.done)/megabyte)
		}
	}
	return len(data), nil
}

func (p *progress) clear() { fmt.Fprint(p.out, "\r\x1b[K") }
