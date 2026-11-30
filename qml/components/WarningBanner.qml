// WarningBanner — a persistent, hard-to-miss notice strip.
//
// The credential downgrade notice uses this. It is deliberately loud: colour,
// border, icon and text all change, so nobody can read past it.
import QtQuick
import ".."

Rectangle {
    id: root
    property string text: ""
    property string detail: ""
    property bool isError: false
    property bool dismissible: false

    readonly property color accent: isError ? DuxTheme.danger : DuxTheme.warning

    visible: text.length > 0
    implicitHeight: column.implicitHeight + DuxTheme.spacingM * 2
    color: Qt.rgba(accent.r, accent.g, accent.b, 0.10)
    radius: DuxTheme.radiusS
    border.width: 1
    border.color: Qt.rgba(accent.r, accent.g, accent.b, 0.55)

    Column {
        id: column
        anchors.left: parent.left
        anchors.right: dismissButton.left
        anchors.verticalCenter: parent.verticalCenter
        anchors.leftMargin: DuxTheme.spacingL
        anchors.rightMargin: DuxTheme.spacingM
        spacing: DuxTheme.spacingXs

        Text {
            width: parent.width
            text: (root.isError ? "⛔ " : "⚠ ") + root.text
            color: root.accent
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
            font.weight: Font.DemiBold
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        }

        Text {
            width: parent.width
            text: root.detail
            visible: root.detail.length > 0
            color: DuxTheme.textMuted
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            lineHeight: 1.25
        }
    }

    Text {
        id: dismissButton
        visible: root.dismissible
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: DuxTheme.spacingM
        text: "✕"
        color: DuxTheme.textMuted
        font.pixelSize: DuxTheme.fontM
        MouseArea {
            anchors.fill: parent
            anchors.margins: -6
            cursorShape: Qt.PointingHandCursor
            onClicked: root.visible = false
        }
    }
}
