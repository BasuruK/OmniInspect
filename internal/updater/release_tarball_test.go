package updater

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestMacReleaseTarballAppliesLikeTheUpdater runs the updater's real extraction
// code (extractTarGz) on the macOS release tarball and checks what a user's
// install would end up with. scripts/smoke_test_macos_package.py runs it in CI
// with OMNIVIEW_RELEASE_TARBALL pointing at the tarball the workflow just built.
//
// The updater flattens every entry into the running binary's directory and
// silently skips entries it considers unsafe, so a tarball is only good when
// the real function extracts exactly one regular file named "omniview".
func TestMacReleaseTarballAppliesLikeTheUpdater(t *testing.T) {
	tarball := os.Getenv("OMNIVIEW_RELEASE_TARBALL")
	if tarball == "" {
		t.Skip("set OMNIVIEW_RELEASE_TARBALL to a macOS release tarball to run this check")
	}

	wantSum, wantSize, entries := tarballBinaryDigest(t, tarball)
	if len(entries) != 1 || entries[0] != "omniview" {
		t.Fatalf("tarball entries = %q, want exactly [omniview]", entries)
	}
	if wantSize > maxArchiveEntrySize {
		t.Fatalf("omniview is %d bytes, over the updater's %d byte entry cap", wantSize, maxArchiveEntrySize)
	}

	// Simulate an existing install: an old binary is already running from destDir.
	destDir := t.TempDir()
	selfPath := filepath.Join(destDir, "omniview")
	if err := os.WriteFile(selfPath, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(tarball, destDir, selfPath); err != nil {
		t.Fatalf("extractTarGz: %v", err)
	}

	got, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range got {
		if filepath.Ext(e.Name()) == ".old" {
			continue // the updater parks the replaced binary as omniview.old
		}
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != "omniview" {
		t.Fatalf("install directory after update = %q, want exactly [omniview]", names)
	}
	info, err := os.Stat(selfPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("installed binary is not executable: %v", info.Mode())
	}
	if info.Size() != wantSize {
		t.Fatalf("installed size = %d, tarball entry = %d", info.Size(), wantSize)
	}
	f, err := os.Open(selfPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(h.Sum(nil)) != wantSum {
		t.Fatal("installed binary differs from the tarball entry")
	}
}

// Characterisation of the updater's rules: tarballs made with `tar -C dir .`
// carry "./" in every entry name, which safeArchiveFileName rejects, and the
// extract loop skips rejected entries without an error. Such a tarball would
// "apply" and install nothing.
func TestExtractTarGzSilentlySkipsDotPrefixedEntries(t *testing.T) {
	for _, tc := range []struct {
		name      string
		entry     string
		extracted bool
	}{
		{"plain name", "omniview", true},
		{"dot-slash prefix, as `tar -C dir .` writes it", "./omniview", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "update.tar.gz")
			writeTestTarGzArchive(t, archive, testArchiveFile{name: tc.entry, content: "new"})
			destDir := t.TempDir()
			if err := extractTarGz(archive, destDir, filepath.Join(destDir, "omniview")); err != nil {
				t.Fatalf("extractTarGz: %v", err)
			}
			_, err := os.Stat(filepath.Join(destDir, "omniview"))
			if tc.extracted != (err == nil) {
				t.Fatalf("extracted = %v, want %v (stat err %v)", err == nil, tc.extracted, err)
			}
		})
	}
}

// tarballBinaryDigest lists the tarball's regular-file entry names and returns the
// sha256 and size of the entry named "omniview".
func tarballBinaryDigest(t *testing.T, tarball string) (sum string, size int64, names []string) {
	t.Helper()
	f, err := os.Open(tarball)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return sum, size, names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		if h.Name == "omniview" {
			d := sha256.New()
			n, err := io.Copy(d, tr)
			if err != nil {
				t.Fatal(err)
			}
			sum, size = hex.EncodeToString(d.Sum(nil)), n
		}
	}
}
