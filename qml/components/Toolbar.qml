// Toolbar — the title strip at the top of each page.
import QtQuick
import ".."

Rectangle {
    id: root
    property string title: ""
    property string subtitle: ""
    property alias extra: extraSlot.children

    implicitHeight: DuxTheme.headerHeight
    color: DuxTheme.surface
    border.color: DuxTheme.border
    border.width: 0
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: 1
        color: DuxTheme.border
    }

    Column {
        anchors.left: parent.left
        anchors.leftMargin: DuxTheme.spacingL
        anchors.verticalCenter: parent.verticalCenter
        spacing: 1

        Text {
            text: root.title
            color: DuxTheme.text
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontM
            font.weight: Font.DemiBold
        }
        Text {
            text: root.subtitle
            visible: root.subtitle.length > 0
            color: DuxTheme.textFaint
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
        }
    }

    Row {
        id: extraSlot
        anchors.right: parent.right
        anchors.rightMargin: DuxTheme.spacingL
        anchors.verticalCenter: parent.verticalCenter
        spacing: DuxTheme.spacingM
    }
}
