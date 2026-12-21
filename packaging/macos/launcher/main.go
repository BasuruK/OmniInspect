// Command launcher is the OmniTracer.app entry point (Contents/MacOS/OmniTracer).
// Double-clicking the app runs it; it hands the real program, the sibling
// "omniview" binary, to Terminal via LaunchServices:
//
//	/usr/bin/open -a Terminal <bundle>/Contents/MacOS/omniview
//
// "open" needs no Automation (Apple Events) permission, unlike AppleScript. The
// launcher replaces itself with "open", so no extra process stays around.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func main() {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "OmniTracer launcher:", err)
		os.Exit(1)
	}
	target := filepath.Join(filepath.Dir(self), "omniview")
	if _, err := os.Stat(target); err != nil {
		fmt.Fprintln(os.Stderr, "OmniTracer launcher: missing", target)
		os.Exit(1)
	}
	err = syscall.Exec("/usr/bin/open", []string{"open", "-a", "Terminal", target}, os.Environ())
	fmt.Fprintln(os.Stderr, "OmniTracer launcher: exec open:", err)
	os.Exit(1)
}
