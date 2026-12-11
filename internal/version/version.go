// Package version holds the single source of truth for the Forkdesk
// version. Runtime code and docs should read from here; releases are also
// tagged in git with the same string.
package version

// Version is the current Forkdesk release version.
const Version = "v0.1.0"

// String returns the version string.
func String() string { return Version }
