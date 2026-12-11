//go:build !windows

// Package folder opens the platform's directory picker.
package folder

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// Pick shows a folder picker and returns the selected directory. An empty
// result with a nil error means the user cancelled or no picker is installed.
func Pick(title string) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		script := `on run argv
	set promptText to item 1 of argv
	set p to POSIX path of (choose folder with prompt promptText)
	return p
end run`
		out, err := exec.Command("osascript", "-e", script, "--", title).Output()
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
				return "", nil
			}
			return "", fmt.Errorf("folder picker: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	case "linux":
		if _, err := exec.LookPath("zenity"); err == nil {
			out, err := exec.Command("zenity", "--file-selection", "--directory", "--title", title).Output()
			if err != nil {
				if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
					return "", nil
				}
				return "", fmt.Errorf("zenity: %w", err)
			}
			return strings.TrimSpace(string(out)), nil
		}
		if _, err := exec.LookPath("kdialog"); err == nil {
			out, err := exec.Command("kdialog", "--getexistingdirectory", title).Output()
			if err != nil {
				if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
					return "", nil
				}
				return "", fmt.Errorf("kdialog: %w", err)
			}
			return strings.TrimSpace(string(out)), nil
		}
		return "", fmt.Errorf("no folder picker found (install zenity or kdialog)")
	default:
		return "", fmt.Errorf("folder picker is unavailable on %s", runtime.GOOS)
	}
}
