// DuxTheme — the single source of truth for colours, shapes, type and metrics.
//
// The canonical layer is Material You: semantic roles (primary, surface
// containers, outline, error) plus a shape scale, a type scale and elevation.
// Pages and components read those roles; nothing hardcodes a colour.
//
// The pre-M3 names (background, surfaceAlt, accent, ...) are kept as readonly
// aliases so old pages and old matugen files keep working while the UI moves to
// the new roles.
//
// It is a QML singleton (declared in qmldir), so there is exactly one instance
// and tests can inspect it directly.
pragma Singleton

import QtQuick

QtObject {
    id: theme

    // --- M3 colour roles -------------------------------------------------
    // Defaults are a dark, neutral M3 palette; a shell palette (matugen) or the
    // user's theme.json replaces them.
    //
    // QML parses `onX` as the signal handler for a property named `x`, so the
    // M3 "on-*" contrast roles cannot be plain properties next to their base
    // role. They live in the `m3` namespace: DuxTheme.m3.onSurface,
    // DuxTheme.m3.onPrimary, ...
    property color primary: "#a8c7fa"
    property color primaryContainer: "#284777"
    property color secondary: "#bec6dc"
    property color secondaryContainer: "#3e4759"
    property color tertiary: "#ddbce0"
    property color error: "#ffb4ab"
    property color errorContainer: "#93000a"

    property color surface: "#111318"
    property color surfaceVariant: "#44474f"
    // The five container levels are M3's way of expressing hierarchy: cards and
    // panels are told apart by tint, not by a 1px border.
    property color surfaceContainerLowest: "#0c0e13"
    property color surfaceContainerLow: "#191c20"
    property color surfaceContainer: "#1d2024"
    property color surfaceContainerHigh: "#282a2f"
    property color surfaceContainerHighest: "#33353a"

    property color outline: "#8e9099"
    property color outlineVariant: "#44474f"
    property color inverseSurface: "#e2e2e9"

    // The contrast ("on-") roles, kept in their own object because QML reserves
    // the onX spelling. Read them as DuxTheme.m3.onSurface etc.
    readonly property QtObject m3: QtObject {
        property color onPrimary: "#0a305f"
        property color onPrimaryContainer: "#d6e3ff"
        property color onSecondary: "#283141"
        property color onSecondaryContainer: "#dae2f9"
        property color onTertiary: "#3f2844"
        property color onError: "#690005"
        property color onErrorContainer: "#ffdad6"
        property color onSurface: "#e2e2e9"
        property color onSurfaceVariant: "#c4c6d0"
        property color inverseOnSurface: "#2f3033"
    }

    // --- legacy aliases (readonly) ---------------------------------------
    // These map onto the M3 roles; they exist only so existing pages and old
    // palette files do not break during the migration.
    readonly property color background: surface
    readonly property color surfaceAlt: surfaceContainerHigh
    readonly property color surfaceHover: surfaceContainerHighest
    readonly property color border: outlineVariant
    readonly property color text: m3.onSurface
    readonly property color textMuted: m3.onSurfaceVariant
    readonly property color textFaint: outline
    readonly property color accent: primary
    readonly property color accentText: m3.onPrimary
    readonly property color unread: primary
    readonly property color warning: secondary
    readonly property color danger: error
    readonly property color success: tertiary

    // --- shape scale ------------------------------------------------------
    property int cornerExtraSmall: 4
    property int cornerSmall: 8
    property int cornerMedium: 12
    property int cornerLarge: 16
    property int cornerExtraLarge: 28
    // Fully rounded: half the control's height. Components use this for buttons.
    function pillRadius(height) {
        return Math.round(height / 2)
    }

    // --- 4dp spacing grid -------------------------------------------------
    property int spacing4: 4
    property int spacing8: 8
    property int spacing12: 12
    property int spacing16: 16
    property int spacing24: 24
    property int spacing32: 32
    // Legacy spacing names, snapped onto the same grid.
    property int spacingXs: spacing4
    property int spacingS: spacing8
    property int spacingM: spacing12
    property int spacingL: spacing16
    property int spacingXl: spacing24

    // --- legacy radius names ---------------------------------------------
    property int radiusS: cornerSmall
    property int radiusM: cornerMedium

    // --- M3 type scale ----------------------------------------------------
    property int fontTitleLarge: 22
    property int fontTitleMedium: 16
    property int fontBodyLarge: 16
    property int fontBodyMedium: 14
    property int fontLabelLarge: 14
    property int fontLabelSmall: 11
    property int weightRegular: Font.Normal
    property int weightMedium: Font.Medium
    // Legacy size names.
    property int fontS: fontLabelSmall
    property int fontM: fontBodyMedium
    property int fontL: fontBodyLarge
    property int fontXl: fontTitleLarge

    property string fontFamily: "Maple Mono NF CN"

    // --- layout metrics ---------------------------------------------------
    property int sidebarWidth: 176
    // M3 list rows are at least 56dp, with 16dp horizontal padding.
    property int rowHeight: 56
    property int headerHeight: 56
    property int pagePadding: spacing16

    // --- elevation --------------------------------------------------------
    // M3 prefers container tint over shadow. elevation 0 means "no shadow";
    // levels 1-3 pick a container level and an optional whisper of shadow.
    property int elevation: 0

    function surfaceForElevation(level) {
        switch (level) {
        case 1: return surfaceContainerLow
        case 2: return surfaceContainerHigh
        case 3: return surfaceContainerHighest
        default: return surfaceContainer
        }
    }

    function shadowOpacity(level) {
        switch (level) {
        case 0: return 0.0
        case 1: return 0.06
        case 2: return 0.10
        default: return 0.14
        }
    }

    // --- palette application ---------------------------------------------
    // Accepts both the M3 role names and the older flat names. Only valid hex
    // values are applied; unknown keys and junk are ignored so a bad theme file
    // cannot blank the UI. Old names are mapped onto their M3 role.
    function applyPalette(palette) {
        if (!palette || typeof palette !== "object")
            return
        var roleKeys = ["primary", "primaryContainer", "secondary", "secondaryContainer",
                        "tertiary", "error", "errorContainer",
                        "surface", "surfaceVariant",
                        "surfaceContainerLowest", "surfaceContainerLow", "surfaceContainer",
                        "surfaceContainerHigh", "surfaceContainerHighest",
                        "outline", "outlineVariant", "inverseSurface"]
        var contrastKeys = ["onPrimary", "onPrimaryContainer", "onSecondary", "onSecondaryContainer",
                            "onTertiary", "onError", "onErrorContainer",
                            "onSurface", "onSurfaceVariant", "inverseOnSurface"]
        var legacyMap = {
            "background": "surface",
            "surfaceAlt": "surfaceContainerHigh",
            "surfaceHover": "surfaceContainerHighest",
            "border": "outlineVariant",
            "text": "m3.onSurface",
            "textMuted": "m3.onSurfaceVariant",
            "textFaint": "outline",
            "accent": "primary",
            "accentText": "m3.onPrimary",
            "unread": "primary",
            "warning": "secondary",
            "danger": "error",
            "success": "tertiary"
        }
        var hex = /^#[0-9a-fA-F]{3,8}$/
        for (var i = 0; i < roleKeys.length; ++i) {
            var value = palette[roleKeys[i]]
            if (typeof value === "string" && hex.test(value))
                theme[roleKeys[i]] = value
        }
        for (var c = 0; c < contrastKeys.length; ++c) {
            var contrast = palette[contrastKeys[c]]
            if (typeof contrast === "string" && hex.test(contrast))
                theme.m3[contrastKeys[c]] = contrast
        }
        for (var legacy in legacyMap) {
            var mapped = palette[legacy]
            if (typeof mapped !== "string" || !hex.test(mapped))
                continue
            var target = legacyMap[legacy]
            if (target.indexOf("m3.") === 0)
                theme.m3[target.substring(3)] = mapped
            else
                theme[target] = mapped
        }
    }

    // --- derived helpers -------------------------------------------------
    // Whether the palette is dark, so components can pick hairline vs shadow.
    readonly property bool dark: luminance(background) < 0.5

    // Relative luminance of a colour, used for contrast decisions.
    function luminance(c) {
        return 0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b
    }

    // readableTextOn returns the palette colour that contrasts with bg.
    function readableTextOn(bg) {
        return luminance(bg) > 0.5 ? "#101318" : text
    }

    // shortDate renders a relative timestamp for list rows: "now", "3m",
    // "2h", "4d", "Nov 30", or "2024-03-01" for older years.
    function shortDate(d) {
        if (!d || isNaN(d.getTime()))
            return "—"
        var now = new Date()
        var ms = now.getTime() - d.getTime()
        if (ms < 0)
            return Qt.formatDate(d, "MMM d")
        var mins = Math.floor(ms / 60000)
        if (mins < 1) return "now"
        if (mins < 60) return mins + "m"
        var hours = Math.floor(mins / 60)
        if (hours < 24) return hours + "h"
        var days = Math.floor(hours / 24)
        if (days < 7) return days + "d"
        if (d.getFullYear() === now.getFullYear())
            return Qt.formatDate(d, "MMM d")
        return Qt.formatDate(d, "yyyy-MM-dd")
    }

    // elide shortens text to n characters with an ellipsis.
    function elide(s, n) {
        if (!s)
            return ""
        s = String(s).replace(/[\r\n\t]+/g, " ")
        return s.length <= n ? s : s.substring(0, n - 1) + "…"
    }
}
