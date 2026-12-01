package uicmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPaletteAcceptsOnlyValidColours(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "theme.json")
	body := `{
	  "background": "#16181d",
	  "accent": "#7aa2f7",
	  "surface": "red",
	  "bogus": "#ffffff",
	  "text": 42,
	  "border": "#333846cc"
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	palette, err := LoadPalette(path)
	if err != nil {
		t.Fatalf("LoadPalette: %v", err)
	}
	if palette["background"] != "#16181d" || palette["accent"] != "#7aa2f7" {
		t.Errorf("valid colours missing: %+v", palette)
	}
	if _, ok := palette["surface"]; ok {
		t.Error("non-hex colour should be dropped")
	}
	if _, ok := palette["bogus"]; ok {
		t.Error("unknown key should be dropped")
	}
	if _, ok := palette["text"]; ok {
		t.Error("non-string value should be dropped")
	}
	if palette["border"] != "#333846cc" {
		t.Errorf("8-digit hex should be accepted, got %q", palette["border"])
	}
}

func TestLoadPaletteAcceptsM3Roles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.json")
	body := `{
	  "primary": "#a8c7fa",
	  "onSurface": "#e2e2e9",
	  "surfaceContainerHighest": "#33353a",
	  "onErrorContainer": "#ffdad6",
	  "accent": "#7aa2f7",
	  "notarole": "#ffffff"
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	palette, err := LoadPalette(path)
	if err != nil {
		t.Fatalf("LoadPalette: %v", err)
	}
	for _, key := range []string{"primary", "onSurface", "surfaceContainerHighest", "onErrorContainer", "accent"} {
		if palette[key] == "" {
			t.Errorf("M3 role %q was dropped", key)
		}
	}
	if _, ok := palette["notarole"]; ok {
		t.Error("unknown key should be dropped")
	}
}

func TestLoadPaletteMissingFileIsNotAnError(t *testing.T) {
	palette, err := LoadPalette(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("missing theme should be fine: %v", err)
	}
	if palette != nil {
		t.Errorf("palette = %v, want nil", palette)
	}
}

func TestLoadPaletteRejectsBrokenJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPalette(path); err == nil {
		t.Fatal("broken JSON should be an error (reported, not fatal)")
	}
}

func TestDefaultThemePathHonoursXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-example")
	if got := DefaultThemePath(); got != "/tmp/xdg-example/dux-mail/theme.json" {
		t.Errorf("DefaultThemePath = %q", got)
	}
}

// TestWriteQuickshellConfigStagesQML pins the dux-qt-base contract: Quickshell
// takes `-p <config>`, rejects extra arguments, and only imports QML from
// inside the config folder, so the tree must be staged next to the config.
func TestWriteQuickshellConfigStagesQML(t *testing.T) {
	entryDir := t.TempDir()
	entry := filepath.Join(entryDir, "Main.qml")
	if err := os.WriteFile(entry, []byte("import QtQuick\nItem {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "ui.json")
	if err := os.WriteFile(snap, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	wrapper, err := writeQuickshellConfig(entry, snap)
	if err != nil {
		t.Fatalf("writeQuickshellConfig: %v", err)
	}
	if filepath.Dir(wrapper) != filepath.Join(filepath.Dir(snap), "qml") {
		t.Errorf("wrapper = %q, want it inside the staged QML tree", wrapper)
	}
	data, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, `import "."`) {
		t.Errorf("config does not import the staged QML directory:\n%s", text)
	}
	if !strings.Contains(text, `snapshotPath: "`+snap+`"`) {
		t.Errorf("config does not pass the snapshot:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(wrapper), "Main.qml")); err != nil {
		t.Errorf("Main.qml was not staged next to the config: %v", err)
	}
}

// TestRenderDuxHostFindsExternalHost covers the optional middle rung of the
// launch chain: a machine with dux-shell (or quickshell's qs) gets that host,
// with the same generated config the in-process runtime would use.
func TestRenderDuxHostFindsExternalHost(t *testing.T) {
	entryDir := t.TempDir()
	entry := filepath.Join(entryDir, "Main.qml")
	if err := os.WriteFile(entry, []byte("import QtQuick\nItem {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "ui.json")
	if err := os.WriteFile(snap, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Both binaries present: the dux-specific name must win over plain qs.
	binDir := t.TempDir()
	for _, name := range []string{"dux-qt-base", "qs"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	cmd, name := renderDuxHost(entry, snap)
	if cmd == nil {
		t.Fatal("renderDuxHost found nothing")
	}
	if name != "dux-qt-base" {
		t.Errorf("host = %q, want dux-qt-base (more specific first)", name)
	}
	if len(cmd.Args) != 3 || cmd.Args[1] != "-p" {
		t.Fatalf("args = %v, want <host> -p <config>", cmd.Args)
	}
	data, err := os.ReadFile(cmd.Args[2])
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}
	if !strings.Contains(string(data), `snapshotPath: "`+snap+`"`) {
		t.Errorf("config does not pass the snapshot:\n%s", data)
	}

	// Only qs present: it is used.
	if err := os.Remove(filepath.Join(binDir, "dux-qt-base")); err != nil {
		t.Fatal(err)
	}
	cmd, name = renderDuxHost(entry, snap)
	if cmd == nil || name != "qs" {
		t.Fatalf("host = %v %q, want qs", cmd, name)
	}
}

// TestRenderDuxHostAbsentKeepsQMLFallback pins that no host is required.
func TestRenderDuxHostAbsentKeepsQMLFallback(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if cmd, name := renderDuxHost("/tmp/Main.qml", "/tmp/ui.json"); cmd != nil || name != "" {
		t.Fatalf("renderDuxHost = %v %q, want no host", cmd, name)
	}
}
