// MailRow — one line of the inbox list.
//
// Columns: unread dot, sender, subject, attachment mark, relative date.
// Colours come exclusively from DuxTheme.
import QtQuick
import ".."

Rectangle {
    id: root
    property var message: null
    property bool selected: false
    property bool hovered: hover.containsMouse

    signal clicked(int uid)

    readonly property bool unread: message && message.seen === false

    height: DuxTheme.rowHeight
    color: selected ? DuxTheme.accent
                    : (unread ? DuxTheme.surfaceAlt
                              : (hovered ? DuxTheme.surfaceHover : "transparent"))
    // A left accent bar marks unread rows without shifting the layout.
    Rectangle {
        anchors.left: parent.left
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        width: 2
        visible: root.unread && !root.selected
        color: DuxTheme.unread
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
        anchors.leftMargin: DuxTheme.spacingM + 4
        anchors.rightMargin: DuxTheme.spacingM

        Text {
            id: sender
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            width: Math.min(112, parent.width * 0.28)
            text: root.message ? DuxTheme.elide(root.message.from, 10) : ""
            color: root.selected ? DuxTheme.accentText
                                 : (root.unread ? DuxTheme.text : DuxTheme.textMuted)
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
            font.weight: root.unread ? Font.DemiBold : Font.Normal
            elide: Text.ElideRight
        }

        Text {
            id: date
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            width: 44
            text: root.message ? DuxTheme.shortDate(root.message.date) : ""
            color: root.selected ? DuxTheme.accentText : DuxTheme.textFaint
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
            horizontalAlignment: Text.AlignRight
            elide: Text.ElideRight
        }

        Text {
            id: attach
            anchors.right: date.left
            anchors.rightMargin: DuxTheme.spacingS
            anchors.verticalCenter: parent.verticalCenter
            visible: root.message && root.message.hasAttachments
            text: "📎"
            color: root.selected ? DuxTheme.accentText : DuxTheme.textMuted
            font.pixelSize: DuxTheme.fontS
        }

        Text {
            id: subject
            anchors.left: sender.right
            anchors.leftMargin: DuxTheme.spacingM
            anchors.right: attach.visible ? attach.left : date.left
            anchors.rightMargin: DuxTheme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            text: root.message ? root.message.subject : ""
            color: root.selected ? DuxTheme.accentText
                                 : (root.unread ? DuxTheme.text : DuxTheme.textMuted)
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontS
            font.weight: root.unread ? Font.DemiBold : Font.Normal
            elide: Text.ElideRight
        }
    }
}
