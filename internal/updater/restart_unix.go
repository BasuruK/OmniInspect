//go:build !windows

package updater

import (
	"fmt"
	"os"
	"syscall"

	"github.com/charmbracelet/x/term"
)

// execFn replaces the process image. A variable so tests can fail it.
var execFn = syscall.Exec

// startupTermState is the terminal mode when the process started (cooked), captured
// before the TUI switches to raw mode, so the exec'd copy does not inherit raw mode
// and later hand a raw terminal back to the shell.
var startupTermState *term.State

func init() {
	if term.IsTerminal(os.Stdin.Fd()) {
		if st, err := term.GetState(os.Stdin.Fd()); err == nil {
			startupTermState = st
		}
	}
}

// resetTerminal undoes the terminal modes the TUI turns on, best effort.
func resetTerminal() {
	if term.IsTerminal(os.Stdout.Fd()) {
		// leave alt screen, show cursor, mouse/paste/focus/sync off, pop kitty keyboard
		fmt.Fprint(os.Stdout, "\x1b[?1049l\x1b[?25h\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1004l\x1b[?2026l\x1b[<u")
	}
	if startupTermState != nil {
		_ = term.Restore(os.Stdin.Fd(), startupTermState)
	}
}

// restartSelf replaces this process with the new binary using exec(2). Unlike the
// old "start a child in a new session" approach, exec keeps the process id, the
// session and the controlling terminal, so the new copy still has /dev/tty and the
// shell does not resume underneath it. Because exec leaves no window to notice a
// child that dies at once, the new binary was already verified before the swap
// (applyArchive). If exec itself fails, the .old backup is put back.
func restartSelf(selfPath string) error {
	resetTerminal()
	err := execFn(selfPath, os.Args, os.Environ())
	// Only reached when exec failed.
	if restoreErr := restoreOldBackups(selfPath); restoreErr != nil {
		return fmt.Errorf("restart: exec failed (%v) and restore failed: %w", err, restoreErr)
	}
	return fmt.Errorf("restart: exec %s: %w", selfPath, err)
}
