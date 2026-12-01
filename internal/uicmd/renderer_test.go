package uicmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// entryAndSnapshot creates a QML entry point and a snapshot file on disk, which
// the renderer plans need for staging.
func entryAndSnapshot(t *testing.T) (entry, snapshot string) {
	t.Helper()
	entryDir := t.TempDir()
	entry = filepath.Join(entryDir, "Main.qml")
	if err := os.WriteFile(entry, []byte("import QtQuick\nItem {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot = filepath.Join(t.TempDir(), "ui.json")
	if err := os.WriteFile(snapshot, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return entry, snapshot
}

// fakeBinary puts an executable stub on PATH and returns the directory.
func fakeBinary(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRendererAcceptsKnownAndRejectsUnknown(t *testing.T) {
	for _, mode := range rendererValues() {
		if err := validateRenderer(mode); err != nil {
			t.Errorf("validateRenderer(%q) = %v, want nil", mode, err)
		}
	}
	err := validateRenderer("wayland")
	if err == nil {
		t.Fatal("unknown renderer accepted")
	}
	for _, want := range rendererValues() {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not list %q", err, want)
		}
	}
}

func TestRunRejectsUnknownRenderer(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--print", "--renderer=wayland"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit = %d, want 2 (usage error)", code)
	}
	for _, want := range []string{"auto", "duxqt", "qml6", "host"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr does not list %q:\n%s", want, stderr.String())
		}
	}
}

func TestRunHelpListsRenderers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--help"}, &stdout, &stderr)
	if code != 0 {
		t.Errorf("--help exit = %d, want 0", code)
	}
	out := stdout.String() + stderr.String()
	if !strings.Contains(out, "--renderer values:") {
		t.Errorf("help does not describe --renderer:\n%s", out)
	}
	for _, want := range rendererValues() {
		if !strings.Contains(out, want) {
			t.Errorf("help does not list %q:\n%s", want, out)
		}
	}
}

func TestPlanRendererAutoFallsBackToQML6(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	bin := t.TempDir()
	fakeBinary(t, bin, "qml6")
	t.Setenv("PATH", bin)

	plan, err := planRenderer(entry, snapshot, rendererAuto)
	if err != nil {
		t.Fatalf("auto: %v", err)
	}
	// On a duxqt build the in-process runtime wins; otherwise qml6.
	if _, _, ok := duxQtInfo(); ok {
		if plan.kind != rendererDuxQt {
			t.Errorf("kind = %q, want duxqt on a tagged build", plan.kind)
		}
		return
	}
	if plan.kind != rendererQML6 {
		t.Errorf("kind = %q, want qml6", plan.kind)
	}
	if plan.cmd == nil || !strings.Contains(strings.Join(plan.cmd.Args, " "), entry) {
		t.Errorf("qml6 command does not reference the entry point: %v", plan.cmd)
	}
}

func TestPlanRendererAutoPrefersHostOverQML6(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	bin := t.TempDir()
	fakeBinary(t, bin, "qs")
	fakeBinary(t, bin, "qml6")
	t.Setenv("PATH", bin)

	plan, err := planRenderer(entry, snapshot, rendererAuto)
	if err != nil {
		t.Fatalf("auto: %v", err)
	}
	if _, _, ok := duxQtInfo(); ok {
		if plan.kind != rendererDuxQt {
			t.Errorf("kind = %q, want duxqt on a tagged build", plan.kind)
		}
		return
	}
	if plan.kind != rendererHost {
		t.Errorf("kind = %q, want host (host outranks qml6)", plan.kind)
	}
	if len(plan.cmd.Args) != 3 || plan.cmd.Args[1] != "-p" {
		t.Errorf("host args = %v, want <host> -p <config>", plan.cmd.Args)
	}
}

func TestPlanRendererForcedQML6(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	bin := t.TempDir()
	fakeBinary(t, bin, "qml6")
	fakeBinary(t, bin, "qs") // present but must be ignored when forced
	t.Setenv("PATH", bin)

	plan, err := planRenderer(entry, snapshot, rendererQML6)
	if err != nil {
		t.Fatalf("forced qml6: %v", err)
	}
	if plan.kind != rendererQML6 {
		t.Errorf("kind = %q, want qml6 even though a host exists", plan.kind)
	}
}

func TestPlanRendererForcedHostMissing(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	t.Setenv("PATH", t.TempDir())

	_, err := planRenderer(entry, snapshot, rendererHost)
	if err == nil {
		t.Fatal("forced host succeeded with no host installed")
	}
	for _, want := range []string{"dux-qt-base", "qs"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestPlanRendererForcedQML6Missing(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	t.Setenv("PATH", t.TempDir())

	_, err := planRenderer(entry, snapshot, rendererQML6)
	if err == nil {
		t.Fatal("forced qml6 succeeded with no qml runtime installed")
	}
	if !strings.Contains(err.Error(), "qml6") {
		t.Errorf("error = %q, want it to name qml6", err)
	}
}

func TestPlanRendererForcedDuxQt(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)

	plan, err := planRenderer(entry, snapshot, rendererDuxQt)
	if _, _, ok := duxQtInfo(); ok {
		if err != nil {
			t.Fatalf("forced duxqt on a tagged build: %v", err)
		}
		if plan.kind != rendererDuxQt || plan.config == "" {
			t.Errorf("plan = %+v, want duxqt with a config", plan)
		}
		if _, statErr := os.Stat(plan.config); statErr != nil {
			t.Errorf("config missing: %v", statErr)
		}
		return
	}
	if err == nil {
		t.Fatal("forced duxqt succeeded on an untagged build")
	}
	if !strings.Contains(err.Error(), "-tags duxqt") {
		t.Errorf("error = %q, want guidance to rebuild with -tags duxqt", err)
	}
}

// TestLaunchForcedHostUnavailableBanner checks the failure is explicit and
// exits non-zero; no Qt is entered, so this is safe in a test binary.
func TestLaunchForcedHostUnavailableBanner(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	t.Setenv("PATH", t.TempDir())

	var stdout, stderr bytes.Buffer
	code := launch(entry, snapshot, rendererHost, &stdout, &stderr)
	if code == 0 {
		t.Fatal("forced host should exit non-zero when no host exists")
	}
	if !strings.Contains(stderr.String(), "renderer=host") {
		t.Errorf("stderr lacks the renderer banner: %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "snapshot is still available") {
		t.Errorf("stderr should say the snapshot exists: %q", stderr.String())
	}
}

func TestLaunchQML6BannerSaysAutoOrForced(t *testing.T) {
	entry, snapshot := entryAndSnapshot(t)
	bin := t.TempDir()
	fakeBinary(t, bin, "qml6")
	t.Setenv("PATH", bin)
	if _, _, ok := duxQtInfo(); ok {
		t.Skip("tagged build prefers the in-process runtime; qml6 banner is covered by plan tests")
	}

	var stdout, stderr bytes.Buffer
	if code := launch(entry, snapshot, rendererAuto, &stdout, &stderr); code != 0 {
		t.Fatalf("auto qml6 exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "renderer=qml6 (auto)") {
		t.Errorf("stdout = %q, want the auto banner", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := launch(entry, snapshot, rendererQML6, &stdout, &stderr); code != 0 {
		t.Fatalf("forced qml6 exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "renderer=qml6 (forced)") {
		t.Errorf("stdout = %q, want the forced banner", stdout.String())
	}
}
