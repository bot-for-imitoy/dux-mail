// TextField — a labelled single-line input.
//
// Written against QtQuick primitives only: importing QtQuick.Controls would
// break the "QtQuick + QtQuick.Layouts only" rule that keeps the UI portable
// across Dux Shell versions.
import QtQuick
import ".."

Item {
    id: field
    property string label: ""
    property string text: ""
    property string placeholder: ""
    signal edited(string value)

    implicitHeight: labelText.implicitHeight + box.height + DuxTheme.spacingXs

    Text {
        id: labelText
        text: field.label
        color: DuxTheme.textFaint
        font.family: DuxTheme.fontFamily
        font.pixelSize: DuxTheme.fontS
    }

    Rectangle {
        id: box
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: labelText.bottom
        anchors.topMargin: DuxTheme.spacingXs
        height: 28
        color: DuxTheme.surfaceAlt
        radius: DuxTheme.radiusS
        border.width: 1
        border.color: entry.activeFocus ? DuxTheme.accent : DuxTheme.border

        TextInput {
            id: entry
            anchors.fill: parent
            anchors.leftMargin: DuxTheme.spacingM
            anchors.rightMargin: DuxTheme.spacingM
            verticalAlignment: TextInput.AlignVCenter
            text: field.text
            color: DuxTheme.text
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontM
            selectByMouse: true
            onTextChanged: field.edited(text)
            clip: true
        }

        Text {
            anchors.fill: parent
            anchors.leftMargin: DuxTheme.spacingM
            verticalAlignment: Text.AlignVCenter
            visible: entry.text.length === 0 && !entry.activeFocus
            text: field.placeholder
            color: DuxTheme.textFaint
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontM
        }
    }
}
