//go:build !windows

package updater

import (
	"OmniView/internal/core/domain"
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// fakeBinary is a shell script that behaves like "omniview --version".
func fakeBinary(version string, exitCode int) string {
	return fmt.Sprintf("#!/bin/sh\necho \"omniview %s\"\nexit %d\n", version, exitCode)
}

// makeTarball writes a .tar.gz holding the given name -> content entries.
func makeTarball(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		body := entries[n]
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// newBundle lays out X.app/Contents/{Info.plist,MacOS/omniview} and returns the
// bundle root and the binary path.
func newBundle(t *testing.T, binary string) (root, self string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "OmniTracer.app")
	macos := filepath.Join(root, "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Contents", "Info.plist"), []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	self = filepath.Join(macos, "omniview")
	if err := os.WriteFile(self, []byte(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, self
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestApplyArchiveIntoBundleLeavesOnlyBinaryAndBackup(t *testing.T) {
	root, self := newBundle(t, fakeBinary("v1.0.0", 0))
	tarball := makeTarball(t, map[string]string{"omniview": fakeBinary("v2.0.0", 0)})

	if err := applyArchive(tarball, filepath.Dir(self), self, "v2.0.0"); err != nil {
		t.Fatalf("applyArchive: %v", err)
	}
	got, _ := os.ReadFile(self)
	if !strings.Contains(string(got), "v2.0.0") {
		t.Fatalf("binary not replaced: %q", got)
	}
	want := []string{"Contents/Info.plist", "Contents/MacOS/omniview", "Contents/MacOS/omniview.old"}
	if files := listFiles(t, root); strings.Join(files, ",") != strings.Join(want, ",") {
		t.Fatalf("bundle files = %v, want %v (no staging dir, notes or leftovers)", files, want)
	}
	// The next start removes the backup; the bundle is then exactly what shipped.
	t.Setenv("HOME", t.TempDir())
	if err := os.Remove(self + ".old"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(self); info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("new binary is not executable: %v", info.Mode())
	}
}

func TestApplyArchiveIgnoresExtraEntries(t *testing.T) {
	root, self := newBundle(t, fakeBinary("v1.0.0", 0))
	tarball := makeTarball(t, map[string]string{
		"omniview":         fakeBinary("v2.0.0", 0),
		"libodpi.dylib":    "junk",
		"RELEASE_NOTES.md": "junk",
	})
	if err := applyArchive(tarball, filepath.Dir(self), self, "v2.0.0"); err != nil {
		t.Fatal(err)
	}
	for _, f := range listFiles(t, root) {
		if strings.Contains(f, "dylib") || strings.Contains(f, "RELEASE_NOTES") {
			t.Fatalf("extra archive entry leaked into bundle: %s", f)
		}
	}
}

func TestApplyArchiveVerificationFailureKeepsOldBinary(t *testing.T) {
	cases := map[string]string{
		"exits non-zero": fakeBinary("v2.0.0", 3),
		"wrong version":  fakeBinary("v9.9.9", 0),
		"not executable": "this is not a program",
	}
	for name, newBin := range cases {
		t.Run(name, func(t *testing.T) {
			root, self := newBundle(t, fakeBinary("v1.0.0", 0))
			before := listFiles(t, root)
			tarball := makeTarball(t, map[string]string{"omniview": newBin})

			err := applyArchive(tarball, filepath.Dir(self), self, "v2.0.0")
			if !errors.Is(err, domain.ErrUpdateVerificationFailed) {
				t.Fatalf("err = %v, want ErrUpdateVerificationFailed", err)
			}
			got, _ := os.ReadFile(self)
			if !strings.Contains(string(got), "v1.0.0") {
				t.Fatalf("old binary was modified: %q", got)
			}
			if after := listFiles(t, root); strings.Join(after, ",") != strings.Join(before, ",") {
				t.Fatalf("files changed after failed verification: %v -> %v", before, after)
			}
		})
	}
}

func TestApplyArchiveMissingBinaryEntry(t *testing.T) {
	root, self := newBundle(t, fakeBinary("v1.0.0", 0))
	before := listFiles(t, root)
	tarball := makeTarball(t, map[string]string{"something-else": "x"})
	err := applyArchive(tarball, filepath.Dir(self), self, "v2.0.0")
	if !errors.Is(err, domain.ErrUpdateBinaryMissing) {
		t.Fatalf("err = %v, want ErrUpdateBinaryMissing", err)
	}
	if after := listFiles(t, root); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Fatalf("files changed: %v -> %v", before, after)
	}
}

func TestApplyArchiveWorksForBareBinary(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "omniview")
	if err := os.WriteFile(self, []byte(fakeBinary("v1.0.0", 0)), 0o755); err != nil {
		t.Fatal(err)
	}
	tarball := makeTarball(t, map[string]string{"omniview": fakeBinary("v2.0.0", 0)})
	if err := applyArchive(tarball, dir, self, "v2.0.0"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(self); !strings.Contains(string(got), "v2.0.0") {
		t.Fatalf("bare binary not replaced: %q", got)
	}
}

func TestRestartSelfRollsBackWhenExecFails(t *testing.T) {
	root, self := newBundle(t, fakeBinary("v1.0.0", 0))
	tarball := makeTarball(t, map[string]string{"omniview": fakeBinary("v2.0.0", 0)})
	if err := applyArchive(tarball, filepath.Dir(self), self, "v2.0.0"); err != nil {
		t.Fatal(err)
	}

	var gotPath string
	orig := execFn
	execFn = func(argv0 string, _ []string, _ []string) error {
		gotPath = argv0
		return errors.New("exec format error")
	}
	defer func() { execFn = orig }()

	err := restartSelf(self)
	if err == nil || !strings.Contains(err.Error(), "exec format error") {
		t.Fatalf("restartSelf err = %v", err)
	}
	if gotPath != self {
		t.Fatalf("exec path = %q, want %q", gotPath, self)
	}
	if got, _ := os.ReadFile(self); !strings.Contains(string(got), "v1.0.0") {
		t.Fatalf("old binary not restored: %q", got)
	}
	if files := listFiles(t, root); strings.Contains(strings.Join(files, ","), ".old") {
		t.Fatalf("backup left behind after restore: %v", files)
	}
}

func TestInstallLocationProblem(t *testing.T) {
	t.Run("translocated", func(t *testing.T) {
		p := "/private/var/folders/xx/AppTranslocation/ABC-123/d/OmniTracer.app/Contents/MacOS/omniview"
		err := installLocationProblem(p)
		var le *InstallLocationError
		if !errors.As(err, &le) || !le.InApp {
			t.Fatalf("err = %v, want InstallLocationError in app", err)
		}
		if !errors.Is(err, domain.ErrUpdateLocationNotWritable) {
			t.Fatal("does not unwrap to ErrUpdateLocationNotWritable")
		}
		if !strings.Contains(le.UserMessage(), "Move OmniTracer to Applications") {
			t.Fatalf("message = %q", le.UserMessage())
		}
	})
	t.Run("writable", func(t *testing.T) {
		_, self := newBundle(t, "x")
		if err := installLocationProblem(self); err != nil {
			t.Fatalf("writable bundle reported: %v", err)
		}
	})
	t.Run("read-only directory", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}
		root, self := newBundle(t, "x")
		dir := filepath.Dir(self)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o755)
		_ = root
		err := installLocationProblem(self)
		var le *InstallLocationError
		if !errors.As(err, &le) || !le.InApp {
			t.Fatalf("err = %v, want InstallLocationError", err)
		}
	})
	t.Run("bare binary message", func(t *testing.T) {
		le := &InstallLocationError{Path: "/x/omniview", Reason: "r"}
		if strings.Contains(le.UserMessage(), "Applications") {
			t.Fatalf("bare-binary message mentions Applications: %q", le.UserMessage())
		}
	})
}

func TestInAppBundle(t *testing.T) {
	if !inAppBundle("/Applications/OmniTracer.app/Contents/MacOS/omniview") {
		t.Fatal("bundle path not detected")
	}
	if inAppBundle("/usr/local/bin/omniview") {
		t.Fatal("bare path detected as bundle")
	}
}

func TestReleaseNotesGoToUserConfigNotBundle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	root, self := newBundle(t, "x")
	dir, err := releaseNotesDir(filepath.Dir(self))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(dir, root) || !strings.HasPrefix(dir, home) {
		t.Fatalf("release notes dir = %q, want under %q and outside %q", dir, home, root)
	}
	if err := writeReleaseNotes(dir, &githubRelease{TagName: "v2", Body: "notes"}); err != nil {
		t.Fatal(err)
	}
	if got := listFiles(t, root); len(got) != 2 {
		t.Fatalf("bundle changed: %v", got)
	}
}

// The update source can be pointed at a local server (gitHubAPIBase is a var).
func TestCheckForUpdateAgainstLocalServer(t *testing.T) {
	asset := expectedAssetName("v9.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v9.0.0", "body": "notes",
			"assets": []map[string]string{{"name": asset, "browser_download_url": "http://x/" + asset}},
		})
	}))
	defer srv.Close()
	old := gitHubAPIBase
	gitHubAPIBase = srv.URL
	defer func() { gitHubAPIBase = old }()

	info, err := CheckForUpdate(t.Context(), "v1.0.0")
	if err != nil || info == nil || info.NewVersion != "v9.0.0" {
		t.Fatalf("CheckForUpdate = %+v, %v", info, err)
	}
	if info, err := CheckForUpdate(t.Context(), "v9.0.0"); err != nil || info != nil {
		t.Fatalf("same version: %+v, %v", info, err)
	}
	_ = runtime.GOOS
}
