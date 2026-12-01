// EmptyState — what a page shows when there is nothing to show.
//
// This is what keeps the offline/degraded views honest: instead of a blank
// window, the user gets a title, a reason, and a hint about what to do next.
// M3: centred, container-free, type-scale driven.
import QtQuick
import ".."

Item {
    id: root
    property string title: "Nothing here"
    property string message: ""
    property string hint: ""
    property bool isError: false

    Column {
        anchors.centerIn: parent
        width: Math.min(440, parent.width - DuxTheme.spacing32 * 2)
        spacing: DuxTheme.spacing16

        // A small glyph keeps the empty state from looking like a broken page.
        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            text: root.isError ? "!" : "✉"
            color: root.isError ? DuxTheme.error : DuxTheme.primary
            font.family: DuxTheme.fontFamily
            font.pixelSize: 40
        }

        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width
            text: root.title
            color: root.isError ? DuxTheme.error : DuxTheme.m3.onSurface
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontTitleMedium
            font.weight: DuxTheme.weightMedium
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        }

        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width
            text: root.message
            visible: root.message.length > 0
            color: DuxTheme.m3.onSurfaceVariant
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontBodyMedium
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            lineHeight: 1.3
        }

        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width
            text: root.hint
            visible: root.hint.length > 0
            color: DuxTheme.outline
            font.family: "monospace"
            font.pixelSize: DuxTheme.fontLabelSmall
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        }
    }
}
