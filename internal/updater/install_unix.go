//go:build !windows

package updater

import (
	"OmniView/internal/core/domain"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ==========================================
// macOS / unix install handling
// ==========================================
//
// On macOS the program usually runs from OmniTracer.app/Contents/MacOS/omniview.
// Rules that follow from that:
//   - nothing but the binary is written into the bundle (the .app seal stays as intact
//     as an in-place binary swap allows): the archive is staged, verified, then only
//     the verified binary is renamed over the old one;
//   - release notes go to the per-user config directory, not the bundle;
//   - a translocated or read-only location is detected before an update is offered.

// releaseBinaryName is the one entry the release tarball carries.
const releaseBinaryName = "omniview"

// verifyTimeout bounds the pre-swap run of the new binary.
const verifyTimeout = 10 * time.Second

// checkInstallLocation reports a *InstallLocationError when the running binary's
// directory cannot take an update. Returns nil when the path cannot be resolved so
// an odd environment never blocks an update that would have worked.
func checkInstallLocation() error {
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	return installLocationProblem(self)
}

// installLocationProblem is the testable core of checkInstallLocation.
func installLocationProblem(selfPath string) error {
	dir := filepath.Dir(selfPath)
	problem := func(reason string) error {
		return &InstallLocationError{Path: selfPath, Reason: reason, InApp: inAppBundle(selfPath)}
	}

	if strings.Contains(selfPath, "/AppTranslocation/") {
		return problem("macOS is running the app from a temporary read-only location")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err == nil && uint64(st.Flags)&mntRdonly != 0 {
		return problem("the app is on a read-only volume")
	}
	if err := syscall.Access(dir, 2 /* W_OK */); err != nil {
		return problem("no permission to write to " + dir)
	}
	return nil
}

// mntRdonly is MNT_RDONLY (darwin/bsd) and ST_RDONLY (linux): both are 1.
const mntRdonly = 1

// inAppBundle reports whether path is inside a macOS .app bundle's Contents/MacOS.
func inAppBundle(path string) bool {
	return strings.Contains(filepath.ToSlash(path), ".app/Contents/MacOS/")
}

// applyArchive stages the archive next to the binary, runs the staged binary with
// --version to check it, and only then swaps it over selfPath (the old binary stays
// as selfPath+".old" so a failed restart can restore it). Nothing else from the
// archive is installed.
func applyArchive(archivePath, selfDir, selfPath, wantVersion string) error {
	// Staged beside the binary so the final rename is atomic (same filesystem) and
	// the staged copy runs on filesystems where the temp dir is noexec. Removed on
	// every path; the bundle is never left with extra files.
	stage, err := os.MkdirTemp(selfDir, ".omniview-stage-")
	if err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	defer os.RemoveAll(stage)

	staged := filepath.Join(stage, releaseBinaryName)
	if err := extractTarGz(archivePath, stage, staged); err != nil {
		return err
	}
	info, err := os.Stat(staged)
	if err != nil || !info.Mode().IsRegular() {
		return domain.ErrUpdateBinaryMissing
	}
	if err := os.Chmod(staged, 0o755); err != nil {
		return fmt.Errorf("chmod staged binary: %w", err)
	}
	if err := verifyNewBinary(staged, wantVersion); err != nil {
		return err
	}
	return replaceFile(staged, selfPath, filepath.Base(selfPath))
}

// verifyNewBinary runs "<path> --version" and requires exit 0 and, when wantVersion
// is set, that the output contains it. This stands in for the 500 ms restart
// rollback, which cannot exist when the restart is an exec.
func verifyNewBinary(path, wantVersion string) error {
	ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: running --version: %v", domain.ErrUpdateVerificationFailed, err)
	}
	if wantVersion != "" && !strings.Contains(string(out), wantVersion) {
		return fmt.Errorf("%w: --version printed %q, want %s", domain.ErrUpdateVerificationFailed,
			strings.TrimSpace(string(out)), wantVersion)
	}
	return nil
}

// releaseNotesDir is the per-user config directory (~/Library/Application Support/OmniTracer
// on macOS), never the bundle.
func releaseNotesDir(_ string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "OmniTracer")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}
