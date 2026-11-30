// EmptyState — what a page shows when there is nothing to show.
//
// This is what keeps the offline/degraded views honest: instead of a blank
// window, the user gets a title, a reason, and a hint about what to do next.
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
        width: Math.min(420, parent.width - DuxTheme.spacingXl * 2)
        spacing: DuxTheme.spacingM

        // A small glyph keeps the empty state from looking like a broken page.
        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            text: root.isError ? "!" : "✉"
            color: root.isError ? DuxTheme.danger : DuxTheme.textFaint
            font.family: DuxTheme.fontFamily
            font.pixelSize: 34
        }

        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width
            text: root.title
            color: root.isError ? DuxTheme.danger : DuxTheme.text
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontM
            font.weight: Font.DemiBold
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        }

        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width
            text: root.message
            visible: root.message.length > 0
            color: DuxTheme.textMuted
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            lineHeight: 1.3
        }

        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width
            text: root.hint
            visible: root.hint.length > 0
            color: DuxTheme.textFaint
            font.family: "monospace"
            font.pixelSize: DuxTheme.fontS
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        }
    }
}
