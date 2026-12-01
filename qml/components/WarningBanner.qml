// WarningBanner — a loud M3 container-tinted notice.
//
// The credential downgrade notice uses this. Colour and icon carry the
// severity; there is no border. Errors use errorContainer, warnings use
// secondaryContainer (M3 keeps error for failures, not for "heads up").
import QtQuick
import ".."

Rectangle {
    id: root
    property string text: ""
    property string detail: ""
    property bool isError: false
    property bool dismissible: false

    readonly property color container: isError ? DuxTheme.errorContainer
                                               : DuxTheme.secondaryContainer
    readonly property color onContainer: isError ? DuxTheme.m3.onErrorContainer
                                                 : DuxTheme.m3.onSecondaryContainer

    visible: text.length > 0
    implicitHeight: column.implicitHeight + DuxTheme.spacing16 * 2
    color: container
    radius: DuxTheme.cornerLarge

    Column {
        id: column
        anchors.left: parent.left
        anchors.right: dismissButton.left
        anchors.verticalCenter: parent.verticalCenter
        anchors.leftMargin: DuxTheme.spacing16
        anchors.rightMargin: DuxTheme.spacing12
        spacing: DuxTheme.spacing4

        Text {
            width: parent.width
            text: (root.isError ? "⛔ " : "⚠ ") + root.text
            color: root.onContainer
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontLabelLarge
            font.weight: DuxTheme.weightMedium
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        }

        Text {
            width: parent.width
            text: root.detail
            visible: root.detail.length > 0
            color: root.onContainer
            opacity: 0.85
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontBodyMedium
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            lineHeight: 1.25
        }
    }

    Text {
        id: dismissButton
        visible: root.dismissible
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: DuxTheme.spacing12
        text: "✕"
        color: root.onContainer
        font.pixelSize: DuxTheme.fontBodyMedium
        MouseArea {
            anchors.fill: parent
            anchors.margins: -8
            cursorShape: Qt.PointingHandCursor
            onClicked: root.visible = false
        }
    }
}
