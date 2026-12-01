// Toolbar — the M3 top app bar strip.
//
// A container level (surfaceContainerLow) separates it from the page; there is
// no divider line.
import QtQuick
import ".."

Rectangle {
    id: root
    property string title: ""
    property string subtitle: ""
    property alias extra: extraSlot.children

    implicitHeight: DuxTheme.headerHeight
    color: DuxTheme.surfaceContainerLow
    radius: DuxTheme.cornerMedium

    Column {
        anchors.left: parent.left
        anchors.leftMargin: DuxTheme.spacing16
        anchors.verticalCenter: parent.verticalCenter
        spacing: 0

        Text {
            text: root.title
            color: DuxTheme.m3.onSurface
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontTitleLarge
            font.weight: DuxTheme.weightMedium
        }
        Text {
            text: root.subtitle
            visible: root.subtitle.length > 0
            color: DuxTheme.m3.onSurfaceVariant
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontLabelSmall
            font.weight: DuxTheme.weightRegular
        }
    }

    Row {
        id: extraSlot
        anchors.right: parent.right
        anchors.rightMargin: DuxTheme.spacing16
        anchors.verticalCenter: parent.verticalCenter
        spacing: DuxTheme.spacing8
    }
}
