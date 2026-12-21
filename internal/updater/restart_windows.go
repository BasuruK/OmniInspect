//go:build windows

package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// createNewProcessGroup is the Windows CREATE_NEW_PROCESS_GROUP creation flag
// (0x00000200). It detaches the child from the parent's process group so that
// Ctrl+Break / console-close signals delivered to the parent are not forwarded
// to the new instance.
const createNewProcessGroup = 0x00000200

// detachSysProcAttr returns the platform-specific SysProcAttr needed to make
// the spawned child survive its parent's exit. On Windows this is the
// CREATE_NEW_PROCESS_GROUP creation flag.
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// ---- Moved verbatim from updater.go (unchanged behaviour on Windows) ----

// restartGracePeriod is how long we wait after StartProcess returns to confirm
// the child actually launched. If the child dies within this window — for
// example because the new binary is corrupt or a required shared library
// could not be loaded — we roll back to the .old backup instead of stranding
// the user with a broken install.
const restartGracePeriod = 500 * time.Millisecond

// restartSelf launches a new instance of the binary and exits the current process.
// The child is started in its own process group so signals sent to the parent's
// group (e.g. SIGHUP from a closing terminal) do not propagate to the new instance.
// If the child exits within restartGracePeriod the previous binary is restored
// from the .old backup and an error is returned without exiting the parent.
func restartSelf(selfPath string) error {
	args := os.Args
	env := os.Environ()
	oldPath := selfPath + ".old"

	// Record whether a .old backup exists so we know whether restoration is
	// possible if the new child fails to start.
	hadOldBackup := false
	if _, err := os.Stat(oldPath); err == nil {
		hadOldBackup = true
	}

	proc, err := os.StartProcess(selfPath, args, &os.ProcAttr{
		Dir:   filepath.Dir(selfPath),
		Env:   env,
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
		Sys:   detachSysProcAttr(),
	})
	if err != nil {
		return fmt.Errorf("failed to restart: %w", err)
	}

	// Wait briefly to confirm the child actually started.
	type waitResult struct {
		state *os.ProcessState
		err   error
	}
	waitCh := make(chan waitResult, 1)
	go func() {
		state, err := proc.Wait()
		waitCh <- waitResult{state: state, err: err}
	}()

	select {
	case result := <-waitCh:
		// A clean exit (e.g. the new version printed a one-shot message and
		// exited 0 within the grace period) is a successful run, not a failure
		// to start. The new binary is on disk; terminate the parent so the
		// running process matches the reported successful update.
		if result.err == nil && result.state.Success() {
			os.Exit(0)
		}
		if hadOldBackup {
			if restoreErr := restoreOldBackups(selfPath); restoreErr != nil {
				return fmt.Errorf("restart: child exited (state: %s) and restore failed: %w", result.state, restoreErr)
			}
		}
		if result.err != nil {
			return fmt.Errorf("restart: child process exited immediately: %w", result.err)
		}
		return fmt.Errorf("restart: child process exited immediately (state: %s)", result.state)
	case <-time.After(restartGracePeriod):
	}

	// Detach the child so it survives our exit.
	proc.Release()
	os.Exit(0)

	return nil // Unreachable, but satisfies the compiler
}
