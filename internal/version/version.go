// Package version holds the single source of truth for the program version.
//
// It is a var, not a const, on purpose: the package build passes
// `-ldflags "-X duxmail/internal/version.Version=$pkgver"` so the installed
// binary reports exactly the version pacman knows about.
package version

// Version is the release version. Keep it in step with packaging/PKGBUILD;
// a test enforces that the two agree.
var Version = "0.2.0"
