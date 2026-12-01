package uicmd

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Renderer selection modes for `dmail ui --renderer`.
const (
	rendererAuto  = "auto"
	rendererDuxQt = "duxqt"
	rendererQML6  = "qml6"
	rendererHost  = "host"
)

// errUnknownRenderer is a usage error, not an availability error.
var errUnknownRenderer = errors.New("unknown renderer")

// rendererValues lists the accepted modes in documentation order.
func rendererValues() []string {
	return []string{rendererAuto, rendererDuxQt, rendererQML6, rendererHost}
}

// rendererHelp is printed by --help and by an invalid value.
const rendererHelp = `--renderer values:
  auto    pick duxqt, then an external host, then qml6 (default)
  duxqt   in-process dux-qt-base runtime (needs -tags duxqt)
  qml6    force the plain qml6 runtime (headless or fallback machines)
  host    force an external dux-qt-base/qs host (dux-shell, quickshell)`

// renderPlan is one resolved way to draw the window.
type renderPlan struct {
	// kind is one of the rendererDuxQt/rendererHost/rendererQML6 constants.
	kind string
	// detail names what was found, for the launch banner.
	detail string
	// cmd is the external process for host/qml6; nil for the in-process path.
	cmd *exec.Cmd
	// config is the generated Quickshell config for duxqt/host.
	config string
}

// planRenderer resolves the requested mode.
//
// auto degrades in a fixed order and never fails while a runtime exists;
// every other mode is exact: if it is unavailable the call fails instead of
// silently rendering with something else. That is the whole point of the flag:
// a renderer mismatch must be visible, not guessed away.
func planRenderer(entry, snapshot, mode string) (*renderPlan, error) {
	switch mode {
	case rendererAuto:
		if plan, err := duxQtPlan(entry, snapshot); err == nil {
			return plan, nil
		}
		if plan, err := hostPlan(entry, snapshot); err == nil {
			return plan, nil
		}
		if plan, err := qmlPlan(entry, snapshot); err == nil {
			return plan, nil
		}
		return nil, errors.New("no QML runtime available: build with -tags duxqt, install dux-shell/quickshell, or install qt6-declarative")

	case rendererDuxQt:
		plan, err := duxQtPlan(entry, snapshot)
		if err != nil {
			return nil, fmt.Errorf("%w; this build has no dux-qt-base support: rebuild with -tags duxqt or use --renderer=qml6", err)
		}
		return plan, nil

	case rendererHost:
		plan, err := hostPlan(entry, snapshot)
		if err != nil {
			return nil, fmt.Errorf("%w; looked for dux-qt-base and qs in PATH", err)
		}
		return plan, nil

	case rendererQML6:
		plan, err := qmlPlan(entry, snapshot)
		if err != nil {
			return nil, err
		}
		return plan, nil

	default:
		return nil, fmt.Errorf("%w: %q; valid values: %s",
			errUnknownRenderer, mode, strings.Join(rendererValues(), ", "))
	}
}

// duxQtPlan uses the in-process runtime when this build links it.
func duxQtPlan(entry, snapshot string) (*renderPlan, error) {
	version, revision, ok := duxQtInfo()
	if !ok {
		return nil, errors.New("dux-qt-base is not linked into this binary")
	}
	wrapper, err := writeQuickshellConfig(entry, snapshot)
	if err != nil {
		return nil, fmt.Errorf("prepare dux-qt-base config: %w", err)
	}
	detail := "dux-qt-base " + version
	if revision != "" {
		detail += " (" + revision + ")"
	}
	return &renderPlan{kind: rendererDuxQt, detail: detail, config: wrapper}, nil
}

// hostPlan finds an external Quickshell host.
func hostPlan(entry, snapshot string) (*renderPlan, error) {
	cmd, name := renderDuxHost(entry, snapshot)
	if cmd == nil {
		return nil, errors.New("no external Quickshell host found")
	}
	return &renderPlan{kind: rendererHost, detail: "external host " + name, cmd: cmd}, nil
}

// qmlPlan finds the plain qml runtime.
func qmlPlan(entry, snapshot string) (*renderPlan, error) {
	cmd, name := renderCommand(entry, snapshot)
	if cmd == nil {
		return nil, errors.New("qml6 not found in PATH (install qt6-declarative)")
	}
	return &renderPlan{kind: rendererQML6, detail: name, cmd: cmd}, nil
}
