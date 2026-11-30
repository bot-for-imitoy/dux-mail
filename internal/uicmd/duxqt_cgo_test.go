//go:build duxqt

package uicmd

import (
	"strings"
	"testing"
)

// TestDuxQtRuntimeIsLinked is the build-tag proof: with -tags duxqt the library
// is really linked and reports its version through dqb_version().
func TestDuxQtRuntimeIsLinked(t *testing.T) {
	version, revision, ok := duxQtInfo()
	if !ok {
		t.Fatal("duxQtInfo reports no version: dqb_version() returned nothing")
	}
	if !strings.Contains(version, ".") {
		t.Errorf("version = %q, want something like 0.4.75", version)
	}
	if revision == "" {
		t.Log("dqb_git_revision() is empty; the AUR build may not embed one")
	}
	t.Logf("linked dux-qt-base %s (revision %q)", version, revision)

	argv := duxQtArgv("dmail", "/tmp/ui-config.qml")
	if len(argv) != 3 || argv[0] != "dmail" || argv[1] != "-p" {
		t.Errorf("argv = %v, want [dmail -p /tmp/ui-config.qml]", argv)
	}
}
