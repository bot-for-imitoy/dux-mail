// DuxTheme — the single source of truth for colours, metrics and fonts.
//
// Every other QML file reads from this object; nothing hardcodes a colour.
// It is a QML singleton (declared in qmldir), so there is exactly one instance
// and tests can inspect it directly.
//
// The Dux Shell can restyle dmail without touching any page: it sets these
// properties before the window loads (or ships its own palette file that
// assigns them). Properties are deliberately writable for that reason.
pragma Singleton

import QtQuick

QtObject {
    id: theme

    // --- palette ---------------------------------------------------------
    // Defaults follow dux-files' dark palette so dmail looks native out of the
    // box, even when no shell palette is supplied.
    property color background: "#16181d"
    property color surface: "#1e2128"
    property color surfaceAlt: "#262a33"
    property color surfaceHover: "#2f3441"
    property color border: "#333846"
    property color text: "#e6e8ee"
    property color textMuted: "#9aa1b1"
    property color textFaint: "#6b7382"
    property color accent: "#7aa2f7"
    property color accentText: "#0d1017"
    property color unread: "#7dcfff"
    property color warning: "#e0af68"
    property color danger: "#f7768e"
    property color success: "#9ece6a"

    // --- metrics ---------------------------------------------------------
    property int spacingXs: 2
    property int spacingS: 4
    property int spacingM: 8
    property int spacingL: 12
    property int spacingXl: 20

    property int radiusS: 3
    property int radiusM: 6

    property int fontS: 11
    property int fontM: 13
    property int fontL: 16
    property int fontXl: 20

    // Maple Mono NF CN is installed on the DMS reference machines; Qt falls
    // back to the default family automatically when it is absent.
    property string fontFamily: "Maple Mono NF CN"

    property int sidebarWidth: 168
    property int rowHeight: 34
    property int headerHeight: 44

    // applyPalette copies a palette object (as produced by matugen) onto the
    // theme. Only known colour properties with valid hex values are applied;
    // anything else is ignored, so a bad theme cannot blank the UI.
    function applyPalette(palette) {
        if (!palette || typeof palette !== "object")
            return
        var keys = ["background", "surface", "surfaceAlt", "surfaceHover", "border",
                    "text", "textMuted", "textFaint",
                    "accent", "accentText", "unread", "warning", "danger", "success"]
        var hex = /^#[0-9a-fA-F]{3,8}$/
        for (var i = 0; i < keys.length; ++i) {
            var value = palette[keys[i]]
            if (typeof value === "string" && hex.test(value))
                theme[keys[i]] = value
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
