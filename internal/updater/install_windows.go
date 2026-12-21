//go:build windows

package updater

// Windows update behaviour is deliberately unchanged: extract the zip into the
// running binary's directory (renaming the locked files to .old), write
// RELEASE_NOTES.md next to the binary and restart with a new process.

// checkInstallLocation never blocks an update on Windows.
func checkInstallLocation() error { return nil }

// applyArchive is the original Windows extraction path.
func applyArchive(archivePath, selfDir, selfPath, _ string) error {
	return extractArchive(archivePath, selfDir, selfPath)
}

// releaseNotesDir is the binary's own directory on Windows (as before).
func releaseNotesDir(selfDir string) (string, error) { return selfDir, nil }
