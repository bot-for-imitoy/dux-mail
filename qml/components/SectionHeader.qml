// A left-aligned section title with an optional count badge (M3 label style).
import QtQuick
import ".."

Item {
    id: header
    property string title: ""
    property string subtitle: ""
    property int count: -1
    implicitHeight: titleText.implicitHeight + subtitleText.implicitHeight
                    + (subtitle.length > 0 ? DuxTheme.spacing4 : 0)

    Text {
        id: titleText
        text: header.title
        color: DuxTheme.m3.onSurfaceVariant
        font.family: DuxTheme.fontFamily
        font.pixelSize: DuxTheme.fontLabelLarge
        font.weight: DuxTheme.weightMedium
        elide: Text.ElideRight
        width: parent.width - badge.width - DuxTheme.spacing12
    }

    // A pill, tinted by container level rather than outlined.
    Rectangle {
        id: badge
        visible: header.count >= 0
        anchors.right: parent.right
        anchors.top: parent.top
        height: 20
        width: Math.max(24, badgeText.implicitWidth + DuxTheme.spacing12)
        radius: DuxTheme.pillRadius(height)
        color: DuxTheme.surfaceContainerHighest

        Text {
            id: badgeText
            anchors.centerIn: parent
            text: header.count >= 0 ? header.count : ""
            color: DuxTheme.m3.onSurfaceVariant
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontLabelSmall
            font.weight: DuxTheme.weightMedium
        }
    }

    Text {
        id: subtitleText
        anchors.top: titleText.bottom
        anchors.topMargin: DuxTheme.spacing4
        width: parent.width
        text: header.subtitle
        visible: subtitle.length > 0
        color: DuxTheme.outline
        font.family: DuxTheme.fontFamily
        font.pixelSize: DuxTheme.fontLabelSmall
        elide: Text.ElideRight
    }
}
