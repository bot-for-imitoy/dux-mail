// A left-aligned section title with an optional count badge.
import QtQuick
import ".."

Item {
    id: header
    property string title: ""
    property string subtitle: ""
    property int count: -1
    implicitHeight: titleText.implicitHeight + subtitleText.implicitHeight
                    + (subtitle.length > 0 ? DuxTheme.spacingXs : 0)

    Text {
        id: titleText
        text: header.title
        color: DuxTheme.text
        font.family: DuxTheme.fontFamily
        font.pixelSize: DuxTheme.fontL
        font.weight: Font.DemiBold
        elide: Text.ElideRight
        width: parent.width - badge.width - DuxTheme.spacingM
    }

    Rectangle {
        id: badge
        visible: header.count >= 0
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.topMargin: 3
        height: 18
        width: Math.max(22, badgeText.implicitWidth + DuxTheme.spacingM)
        radius: 9
        color: DuxTheme.surfaceAlt
        border.color: DuxTheme.border
        border.width: 1

        Text {
            id: badgeText
            anchors.centerIn: parent
            text: header.count >= 0 ? header.count : ""
            color: DuxTheme.textMuted
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
        }
    }

    Text {
        id: subtitleText
        anchors.top: titleText.bottom
        anchors.topMargin: DuxTheme.spacingXs
        width: parent.width
        text: header.subtitle
        visible: subtitle.length > 0
        color: DuxTheme.textFaint
        font.family: DuxTheme.fontFamily
        font.pixelSize: DuxTheme.fontS
        elide: Text.ElideRight
    }
}
