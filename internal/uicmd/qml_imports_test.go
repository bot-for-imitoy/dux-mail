package uicmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// allowedImports are the only Qt modules the shipped QML may import.
//
// Pages and components are restricted to QtQuick and QtQuick.Layouts, plus the
// local DuxTheme singleton. Anything else (Controls, Quickshell, ...) would
// either not exist on a bare DMS session or tie the UI to one host.
var allowedImports = map[string]bool{
	"QtQuick":         true,
	"QtQuick.Layouts": true,
	"QtQml":           true,
	"QtTest":          true, // tests only; checked separately
}

var importLine = regexp.MustCompile(`(?m)^\s*import\s+([A-Za-z][\w.]*)\s*([0-9.]+)?\s*$`)

// TestQMLImportsAreRestricted enforces the "only QtQuick" rule mechanically.
//
// A reviewer cannot be relied on to notice one stray import, and the failure
// mode is silent on a machine that happens to have the module installed.
func TestQMLImportsAreRestricted(t *testing.T) {
	root := filepath.Join("..", "..", "qml")

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".qml") {
			return nil
		}

		isTest := strings.Contains(filepath.ToSlash(path), "/tests/")

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range importLine.FindAllStringSubmatch(string(data), -1) {
			mod := m[1]
			if allowedImports[mod] {
				if mod == "QtTest" && !isTest {
					t.Errorf("%s imports QtTest outside the test directory", path)
				}
				continue
			}
			// Relative imports (".", "..", "../pages") never match the regex,
			// so anything reaching here is a Qt module.
			t.Errorf("%s imports disallowed module %q; only QtQuick and "+
				"QtQuick.Layouts are permitted", path, mod)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk qml: %v", err)
	}
}

// TestQMLHasNoHardcodedColours keeps the palette in DuxTheme only.
//
// Colours are matched as hex literals; the theme file itself is exempt because
// that is where the defaults live.
func TestQMLHasNoHardcodedColours(t *testing.T) {
	root := filepath.Join("..", "..", "qml")
	hexColour := regexp.MustCompile(`"#[0-9a-fA-F]{3,8}"`)

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".qml") {
			return nil
		}
		if filepath.Base(path) == "DuxTheme.qml" {
			return nil // the palette definition lives here by design
		}
		isTest := strings.Contains(filepath.ToSlash(path), "/tests/")
		if isTest {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if matches := hexColour.FindAllString(string(data), -1); len(matches) > 0 {
			t.Errorf("%s hardcodes %v; read the colour from DuxTheme instead",
				path, matches)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk qml: %v", err)
	}
}

// TestQMLFilesExist guards the entry point the launcher looks up.
func TestQMLFilesExist(t *testing.T) {
	root := filepath.Join("..", "..", "qml")
	for _, rel := range []string{
		"Main.qml",
		"DuxTheme.qml",
		"qmldir",
		"models/MailStore.qml",
		"pages/InboxPage.qml",
		"pages/MessagePage.qml",
		"pages/AccountsPage.qml",
		"components/qmldir",
		"components/MailRow.qml",
		"components/EmptyState.qml",
		"components/WarningBanner.qml",
		"tests/tst_pages.qml",
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("missing QML file %s: %v", rel, err)
		}
	}
}
