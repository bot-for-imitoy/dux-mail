//go:build !duxqt

package uicmd

import "errors"

// errDuxQtNotBuilt explains the default build's runtime story: the library is
// optional and only linked when dmail is built with `-tags duxqt`.
var errDuxQtNotBuilt = errors.New("this dmail build does not include the dux-qt-base runtime (build with -tags duxqt)")

// duxQtInfo reports that the runtime is not linked into this binary.
func duxQtInfo() (version, revision string, ok bool) {
	return "", "", false
}

// runDuxQt is unreachable in the default build.
func runDuxQt([]string) int { return -1 }
