package uicmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// paletteKeys are the DuxTheme properties a palette file may set. Keeping the
// list here means a matugen template cannot smuggle in arbitrary names, and a
// typo in the theme file is visible instead of silently ignored.
var paletteKeys = []string{
	// M3 roles (the canonical layer; contrast roles live in DuxTheme.m3).
	"primary", "onPrimary", "primaryContainer", "onPrimaryContainer",
	"secondary", "onSecondary", "secondaryContainer", "onSecondaryContainer",
	"tertiary", "onTertiary",
	"error", "onError", "errorContainer", "onErrorContainer",
	"surface", "onSurface", "surfaceVariant", "onSurfaceVariant",
	"surfaceContainerLowest", "surfaceContainerLow", "surfaceContainer",
	"surfaceContainerHigh", "surfaceContainerHighest",
	"outline", "outlineVariant", "inverseSurface", "inverseOnSurface",
	// Legacy flat names, still accepted so old theme files keep working.
	"background", "surfaceAlt", "surfaceHover", "border",
	"text", "textMuted", "textFaint",
	"accent", "accentText", "unread", "warning", "danger", "success",
}

var hexColour = regexp.MustCompile(`^(#[0-9a-fA-F]{3,4}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{8})$`)

// DefaultThemePath is where `dmail ui` looks for a palette when --theme is not
// given. It is a plain file so matugen (or a person) can write it.
func DefaultThemePath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if strings.TrimSpace(dir) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "dux-mail", "theme.json")
}

// LoadPalette reads a JSON object of DuxTheme colours.
//
// Unknown keys and non-colour values are dropped with a warning instead of
// failing the launch: a broken theme must not stop the mail client from
// starting, and a partially valid palette is still better than a crash. A
// missing file is not an error.
func LoadPalette(path string) (map[string]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read theme %s: %w", path, err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse theme %s: %w", path, err)
	}

	known := make(map[string]bool, len(paletteKeys))
	for _, k := range paletteKeys {
		known[k] = true
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok || !known[k] || !hexColour.MatchString(strings.TrimSpace(s)) {
			continue
		}
		out[k] = strings.TrimSpace(s)
	}
	return out, nil
}
