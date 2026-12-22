package ios

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed apple/NidusDevice.xcodeproj/project.pbxproj
//go:embed apple/NidusDevice.xcodeproj/project.xcworkspace/contents.xcworkspacedata
//go:embed apple/NidusDevice.xcodeproj/xcshareddata/xcschemes/NidusDevice.xcscheme
//go:embed apple/Runner.swift
var iosProject embed.FS

// prebuilt holds the archive from build-runner.sh, which is not in git.
//
//go:embed all:prebuilt
var prebuilt embed.FS

const (
	iosBuildTimeout   = 3 * time.Minute
	maxRunnerFileSize = 64 << 20
)

// sourceHash identifies the runner source a build was made from.
func sourceHash() string {
	digest := sha256.New()
	err := fs.WalkDir(iosProject, "apple", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := iosProject.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(digest, "%s\x00%d\x00", path, len(data))
		digest.Write(data)
		return nil
	})
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", digest.Sum(nil)[:12])
}

func archiveName() string { return "runner-" + sourceHash() + ".tar.gz" }

// prebuiltRunner returns the embedded runner, if this binary has one built from the current source.
func prebuiltRunner() ([]byte, bool) {
	data, err := prebuilt.ReadFile("prebuilt/" + archiveName())
	return data, err == nil
}

func packRunner(products string, out io.Writer) error {
	compressed := gzip.NewWriter(out)
	archive := tar.NewWriter(compressed)
	if err := archive.AddFS(os.DirFS(products)); err != nil {
		return err
	}
	return errors.Join(archive.Close(), compressed.Close())
}

func unpackRunner(data []byte, directory string) error {
	compressed, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	archive := tar.NewReader(compressed)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !filepath.IsLocal(header.Name) {
			return fmt.Errorf("runner archive has an unsafe path %q", header.Name)
		}
		target := filepath.Join(directory, header.Name)
		switch header.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, 0700)
		case tar.TypeReg:
			if err = os.MkdirAll(filepath.Dir(target), 0700); err == nil {
				var file *os.File
				file, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, header.FileInfo().Mode().Perm()&0700)
				if err == nil {
					_, copyErr := io.Copy(file, io.LimitReader(archive, maxRunnerFileSize))
					err = errors.Join(copyErr, file.Close())
				}
			}
		default:
			err = fmt.Errorf("runner archive has an unsupported entry %q", header.Name)
		}
		if err != nil {
			return err
		}
	}
}

// buildRunner compiles the runner and moves its products to target, which must not exist.
func buildRunner(target string) error {
	work, err := os.MkdirTemp(filepath.Dir(target), ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	err = fs.WalkDir(iosProject, "apple", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		destination := filepath.Join(work, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.Mkdir(destination, 0700)
		}
		data, err := iosProject.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destination, data, 0600)
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), iosBuildTimeout)
	defer cancel()
	derived := filepath.Join(work, "derived")
	command := exec.CommandContext(ctx, "xcodebuild", "build-for-testing",
		"-project", filepath.Join(work, "apple", "NidusDevice.xcodeproj"),
		"-scheme", "NidusDevice",
		"-destination", "generic/platform=iOS Simulator",
		"-derivedDataPath", derived, "CODE_SIGNING_ALLOWED=NO")
	command.Env = iosEnvironment()
	command.WaitDelay = 2 * time.Second
	if output, err := command.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")
		return fmt.Errorf("build iOS XCTest runner: %w\n%s", err, strings.Join(lines[max(0, len(lines)-iosLogTailLines):], "\n"))
	}
	products := filepath.Join(derived, "Build", "Products")
	symbols, err := filepath.Glob(filepath.Join(products, "*", "*.dSYM"))
	if err != nil {
		return err
	}
	for _, path := range symbols {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return os.Rename(products, target)
}

// cachedRunner returns the products built on this Mac for this source and Xcode, building them once.
func cachedRunner() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), iosStopTimeout)
	defer cancel()
	version, err := exec.CommandContext(ctx, "xcodebuild", "-version").Output()
	if err != nil {
		return "", fmt.Errorf("read the Xcode version (is Xcode installed?): %w", err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(cache, "nidus-device", "ios-runner")
	digest := sha256.Sum256(version)
	target := filepath.Join(root, fmt.Sprintf("%s-%x", sourceHash(), digest[:6]))
	if _, err := os.Stat(target); err == nil {
		return target, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if err := buildRunner(target); err != nil {
		if _, statErr := os.Stat(target); statErr == nil {
			return target, nil
		}
		return "", err
	}
	return target, nil
}

var testingEnvironment = regexp.MustCompile(`(?s)<key>TestingEnvironmentVariables</key>\s*<dict>.*?</dict>`)

// searchPaths are the variables Xcode sets so that the runner finds XCTest, each with the value
// expected for it: the products directory, then a directory of the simulator platform.
var searchPaths = []struct {
	name, fallback string
	value          *regexp.Regexp
}{
	{"DYLD_FRAMEWORK_PATH", "DYLD_FALLBACK_FRAMEWORK_PATH", searchPathValue("DYLD_FRAMEWORK_PATH", "Library/Frameworks")},
	{"DYLD_LIBRARY_PATH", "DYLD_FALLBACK_LIBRARY_PATH", searchPathValue("DYLD_LIBRARY_PATH", "usr/lib")},
}

func searchPathValue(name, directory string) *regexp.Regexp {
	return regexp.MustCompile(`<key>` + name + `</key>(\s*<string>__TESTROOT__/[^:<]+:__PLATFORMS__/iPhoneSimulator\.platform/Developer/` + regexp.QuoteMeta(directory) + `</string>)`)
}

// withFallbackSearchPaths moves the runner's two library search paths in an xctestrun file to
// their DYLD_FALLBACK_ variables. dyld tries the first kind before the normal location of every
// library and the second kind after it, which makes the runner start about half a second sooner.
// It reports false, and changes nothing, unless the file has exactly the expected shape.
func withFallbackSearchPaths(xctestrun []byte) ([]byte, bool) {
	blocks := testingEnvironment.FindAllIndex(xctestrun, -1)
	if len(blocks) != 1 {
		return xctestrun, false
	}
	start, end := blocks[0][0], blocks[0][1]
	block := xctestrun[start:end]
	if bytes.Contains(block, []byte("DYLD_FALLBACK_")) {
		return xctestrun, false
	}
	for _, path := range searchPaths {
		if bytes.Count(block, []byte("<key>"+path.name+"</key>")) != 1 || !path.value.Match(block) {
			return xctestrun, false
		}
		block = path.value.ReplaceAll(block, []byte("<key>"+path.fallback+"</key>${1}"))
	}
	return bytes.Join([][]byte{xctestrun[:start], block, xctestrun[end:]}, nil), true
}

// quietSettings keep XCTest from recording the simulator's screen, which it does by default from
// the start of a session to the end of its runner. A runner that doesn't end cleanly leaves that
// video in the simulator. SystemAttachmentLifetime is the one that stops it. Without that key
// XCTest records, and PreferredScreenCaptureFormat only swaps the video for as many screenshots.
var quietSettings = []struct {
	key, value string
	// written matches the setting as Xcode writes it, whatever its value.
	written *regexp.Regexp
}{
	{"SystemAttachmentLifetime", "<string>keepNever</string>", settingOf("SystemAttachmentLifetime", "string")},
	{"UserAttachmentLifetime", "<string>keepNever</string>", settingOf("UserAttachmentLifetime", "string")},
	{"DiagnosticCollectionPolicy", "<integer>0</integer>", settingOf("DiagnosticCollectionPolicy", "integer")},
}

func settingOf(key, kind string) *regexp.Regexp {
	return regexp.MustCompile(`(<key>` + key + `</key>\s*)<` + kind + `>[^<]*</` + kind + `>`)
}

// withQuietSettings sets quietSettings in an xctestrun file. It returns the keys Xcode didn't
// write as expected: a missing one is added, and one of another shape is left alone. A file without
// exactly one test target is returned unchanged, with every key.
func withQuietSettings(xctestrun []byte) (quiet []byte, unexpected []string) {
	oneTarget := len(testingEnvironment.FindAllIndex(xctestrun, 2)) == 1
	for _, setting := range quietSettings {
		name := []byte("<key>" + setting.key + "</key>")
		switch count := bytes.Count(xctestrun, name); {
		case oneTarget && count == 1 && setting.written.Match(xctestrun):
			xctestrun = setting.written.ReplaceAll(xctestrun, []byte("${1}"+setting.value))
			continue
		case oneTarget && count == 0:
			// The test target's own settings are beside its testing environment.
			at := testingEnvironment.FindIndex(xctestrun)[0]
			xctestrun = slices.Concat(xctestrun[:at], name, []byte(setting.value), xctestrun[at:])
		}
		unexpected = append(unexpected, setting.key)
	}
	return xctestrun, unexpected
}

// prepareXctestrun rewrites the xctestrun file at path before a runner starts from it: always with
// quietSettings, and with fallback search paths if asked. It reports whether the search paths
// changed, and the quiet settings Xcode didn't write as expected.
func prepareXctestrun(path string, fallbackPaths bool) (rewritten bool, unexpected []string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, nil, err
	}
	data, unexpected = withQuietSettings(data)
	if fallbackPaths {
		data, rewritten = withFallbackSearchPaths(data)
	}
	return rewritten, unexpected, os.WriteFile(path, data, 0600)
}
