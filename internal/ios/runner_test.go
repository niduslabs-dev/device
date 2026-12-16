package ios

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"flag"
	"os"
	"path/filepath"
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
