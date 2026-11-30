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

// TestRenderCommandWritesQuickshellConfig covers the dux-qt-base contract:
// Quickshell takes `-p <config>` and rejects extra arguments, so the wrapper
// must carry both the entry point and the snapshot.
func TestRenderCommandWritesQuickshellConfig(t *testing.T) {
	bin := t.TempDir()
	fake := filepath.Join(bin, "dux-qt-base")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	entryDir := t.TempDir()
	entry := filepath.Join(entryDir, "Main.qml")
	if err := os.WriteFile(entry, []byte("import QtQuick\nItem {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "ui.json")
	if err := os.WriteFile(snap, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd, name := renderCommand(entry, snap)
	if name != "dux-qt-base" {
		t.Fatalf("renderer = %q, want dux-qt-base", name)
	}
	if len(cmd.Args) != 3 || cmd.Args[1] != "-p" {
		t.Fatalf("args = %v, want [dux-qt-base -p <config>]", cmd.Args)
	}
	wrapper := cmd.Args[2]
	data, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, `import "."`) {
		t.Errorf("config does not import the staged QML directory:\n%s", text)
	}
	staged := filepath.Join(filepath.Dir(wrapper), "Main.qml")
	if _, err := os.Stat(staged); err != nil {
		t.Errorf("QML tree was not staged next to the config: %v", err)
	}
	if !strings.Contains(text, `snapshotPath: "`+snap+`"`) {
		t.Errorf("config does not pass the snapshot:\n%s", text)
	}
	if !strings.Contains(text, "Main {") {
		t.Errorf("config does not instantiate Main:\n%s", text)
	}
}
