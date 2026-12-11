// Package term launches and drives a shell in a Windows pseudo console.
package term

import "forkdesk/internal/cmdline"

// Split parses a shell command into program and arguments.
func Split(s string) []string { return cmdline.Split(s) }

// Quote makes one argument safe to include in a Windows command line.
func Quote(arg string) string { return cmdline.Quote(arg) }
