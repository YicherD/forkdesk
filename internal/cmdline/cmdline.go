// Package cmdline parses and quotes Windows command lines.
package cmdline

import "strings"

// Split parses a command string into program and arguments. Double quotes
// group arguments; backslashes are kept literal.
func Split(s string) []string {
	var out []string
	var cur strings.Builder
	quote := false
	started := false
	for _, r := range s {
		switch {
		case r == '"':
			quote = !quote
			started = true
		case r == ' ' || r == '\t':
			if !quote {
				if started {
					out = append(out, cur.String())
					cur.Reset()
					started = false
				}
			} else {
				cur.WriteRune(r)
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		out = append(out, cur.String())
	}
	return out
}

// Quote makes one argument safe to include in a Windows command line.
func Quote(arg string) string {
	if arg == "" || strings.ContainsAny(arg, " \t\"") {
		return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
	}
	return arg
}
