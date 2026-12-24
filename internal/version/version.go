// Package version exposes build metadata, injected at link time via -ldflags.
package version

var (
	// Version is the semantic version or git tag of the build.
	Version = "dev"
	// Commit is the git SHA of the build.
	Commit = "none"
	// Date is the build timestamp.
	Date = "unknown"
)
