package updater

import (
	"OmniView/internal/core/domain"
	"fmt"
)

// InstallLocationError says why the running copy cannot be updated in place and
// what the user should do. It unwraps to domain.ErrUpdateLocationNotWritable.
type InstallLocationError struct {
	Path   string // resolved path of the running binary
	Reason string // short cause, e.g. "the app is running from a read-only location"
	InApp  bool   // the binary is inside a macOS .app bundle
}

func (e *InstallLocationError) Error() string {
	return fmt.Sprintf("%s: %s", domain.ErrUpdateLocationNotWritable, e.Reason)
}

func (e *InstallLocationError) Unwrap() error { return domain.ErrUpdateLocationNotWritable }

// UserMessage is the text shown in the TUI.
func (e *InstallLocationError) UserMessage() string {
	if e.InApp {
		return "A newer version is available, but this copy of OmniTracer cannot update itself (" + e.Reason + "). " +
			"Move OmniTracer to Applications (drag it there in Finder; use ~/Applications if you have no admin rights), then reopen it from there."
	}
	return "A newer version is available, but this copy cannot update itself (" + e.Reason + "). " +
		"Move it to a writable folder and run it from there."
}
