// MailRow — one M3 list row.
//
// Hierarchy comes from container tint and shape, never from a 1px border:
// selected rows use secondaryContainer, unread rows sit one container level
// above the page, and the row itself is rounded (cornerMedium).
import QtQuick
import ".."

Rectangle {
    id: root
    property var message: null
    property bool selected: false
    property bool hovered: hover.containsMouse

    signal clicked(int uid)

    readonly property bool unread: message && message.seen === false
    readonly property color rowText: selected ? DuxTheme.m3.onSecondaryContainer
                                              : DuxTheme.m3.onSurface

    // M3 list rows are at least 56dp tall with 16dp horizontal padding.
    height: DuxTheme.rowHeight
    radius: DuxTheme.cornerMedium
    color: selected ? DuxTheme.secondaryContainer
                    : (unread ? DuxTheme.surfaceContainerHigh
                              : (hovered ? DuxTheme.surfaceContainerHighest : "transparent"))

    // A slim accent bar, not a border: it marks unread rows without shifting text.
    Rectangle {
        anchors.left: parent.left
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.topMargin: DuxTheme.spacing16
        anchors.bottomMargin: DuxTheme.spacing16
        width: 3
        radius: 2
        visible: root.unread && !root.selected
        color: DuxTheme.primary
    }

    MouseArea {
        id: hover
        anchors.fill: parent
        hoverEnabled: true
        cursorShape: Qt.PointingHandCursor
        onClicked: root.clicked(root.message ? root.message.uid : 0)
    }

    Item {
        anchors.fill: parent
        anchors.leftMargin: DuxTheme.spacing16 + 4
        anchors.rightMargin: DuxTheme.spacing16

        Text {
            id: sender
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            width: Math.min(136, parent.width * 0.28)
            text: root.message ? DuxTheme.elide(root.message.from, 12) : ""
            color: root.selected ? DuxTheme.m3.onSecondaryContainer
                                 : DuxTheme.m3.onSurfaceVariant
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontLabelLarge
            font.weight: root.unread ? DuxTheme.weightMedium : DuxTheme.weightRegular
            elide: Text.ElideRight
        }

        Text {
            id: date
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            width: 48
            text: root.message ? DuxTheme.shortDate(root.message.date) : ""
            color: root.selected ? DuxTheme.m3.onSecondaryContainer : DuxTheme.outline
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontLabelSmall
            font.weight: DuxTheme.weightRegular
            horizontalAlignment: Text.AlignRight
            elide: Text.ElideRight
        }

        Text {
            id: attach
            anchors.right: date.left
            anchors.rightMargin: DuxTheme.spacing8
            anchors.verticalCenter: parent.verticalCenter
            visible: root.message && root.message.hasAttachments
            text: "📎"
            color: root.selected ? DuxTheme.m3.onSecondaryContainer : DuxTheme.m3.onSurfaceVariant
            font.pixelSize: DuxTheme.fontLabelSmall
        }

        Text {
            id: subject
            anchors.left: sender.right
            anchors.leftMargin: DuxTheme.spacing16
            anchors.right: attach.visible ? attach.left : date.left
            anchors.rightMargin: DuxTheme.spacing12
            anchors.verticalCenter: parent.verticalCenter
            text: root.message ? root.message.subject : ""
            color: root.rowText
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontBodyMedium
            font.weight: root.unread ? DuxTheme.weightMedium : DuxTheme.weightRegular
            elide: Text.ElideRight
        }
    }
}
