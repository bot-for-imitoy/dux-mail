//go:build duxqt

// Package uicmd links the dux-qt-base runtime directly.
//
// dux-qt-base is not an executable: it is Quickshell built as a shared library
// with a C entry point, `dqb_main(argc, argv)`, which must be called from the
// process's main thread. This file is only compiled with `-tags duxqt`, so a
// default build has no dependency on the library at all.
package uicmd

/*
#cgo pkg-config: dux-qt-base
#include <dux-qt-base/dux_qt_base.h>
#include <stdlib.h>
*/
import "C"

import (
	"runtime"
	"unsafe"
)

// duxQtInfo reports the linked runtime's version.
func duxQtInfo() (version, revision string, ok bool) {
	version = C.GoString(C.dqb_version())
	revision = C.GoString(C.dqb_git_revision())
	return version, revision, version != ""
}

// runDuxQt enters the Quickshell event loop and blocks until it exits.
//
// runtime.LockOSThread is essential: dqb_main documents that it must run on the
// main thread, while a Go goroutine may otherwise migrate between OS threads.
// main() also locks the main goroutine first, so this call happens on the
// thread the process started on.
func runDuxQt(argv []string) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if len(argv) == 0 {
		argv = []string{"dmail"}
	}
	cArgv := make([]*C.char, len(argv)+1)
	for i, arg := range argv {
		cArgv[i] = C.CString(arg)
		defer C.free(unsafe.Pointer(cArgv[i]))
	}
	return int(C.dqb_main(C.int(len(argv)), (**C.char)(unsafe.Pointer(&cArgv[0]))))
}
