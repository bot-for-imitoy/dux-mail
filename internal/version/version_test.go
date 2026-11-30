package version

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestVersionMatchesPKGBUILD keeps the binary's reported version and the
// package version from drifting apart: an installed dmail must never claim a
// pkgver pacman does not know.
func TestVersionMatchesPKGBUILD(t *testing.T) {
	path := filepath.Join("..", "..", "packaging", "PKGBUILD")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	m := regexp.MustCompile(`(?m)^pkgver=(\S+)$`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatalf("no pkgver in %s", path)
	}
	if m[1] != Version {
		t.Errorf("PKGBUILD pkgver = %q, program version = %q: they must match", m[1], Version)
	}
}
