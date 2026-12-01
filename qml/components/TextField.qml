// TextField — an M3 filled text field.
//
// Written against QtQuick primitives only: importing QtQuick.Controls would
// break the "QtQuick + QtQuick.Layouts only" rule that keeps the UI portable
// across Dux Shell versions.
//
// M3 filled fields have a tonal container (surfaceContainerHighest), a 12dp
// radius, a 56dp height and a bottom indicator instead of an outline.
import QtQuick
import ".."

Item {
    id: field
    property string label: ""
    property string text: ""
    property string placeholder: ""
    signal edited(string value)

    implicitHeight: labelText.implicitHeight + box.height + DuxTheme.spacing4

    Text {
        id: labelText
        text: field.label
        color: DuxTheme.m3.onSurfaceVariant
        font.family: DuxTheme.fontFamily
        font.pixelSize: DuxTheme.fontLabelSmall
        font.weight: DuxTheme.weightMedium
    }

    Rectangle {
        id: box
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: labelText.bottom
        anchors.topMargin: DuxTheme.spacing4
        height: 56
        color: DuxTheme.surfaceContainerHighest
        radius: DuxTheme.cornerMedium

        TextInput {
            id: entry
            anchors.fill: parent
            anchors.leftMargin: DuxTheme.spacing16
            anchors.rightMargin: DuxTheme.spacing16
            verticalAlignment: TextInput.AlignVCenter
            text: field.text
            color: DuxTheme.m3.onSurface
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontBodyLarge
            selectByMouse: true
            onTextChanged: field.edited(text)
            clip: true
        }

        Text {
            anchors.fill: parent
            anchors.leftMargin: DuxTheme.spacing16
            verticalAlignment: Text.AlignVCenter
            visible: entry.text.length === 0 && !entry.activeFocus
            text: field.placeholder
            color: DuxTheme.m3.onSurfaceVariant
            font.family: DuxTheme.fontFamily
            font.pixelSize: DuxTheme.fontBodyLarge
        }

        // M3's state indicator: a quiet 1dp line that becomes a 2dp primary
        // line on focus. It is inset so it follows the rounded container.
        Rectangle {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.leftMargin: DuxTheme.cornerMedium
            anchors.rightMargin: DuxTheme.cornerMedium
            height: entry.activeFocus ? 2 : 1
            radius: 1
            color: entry.activeFocus ? DuxTheme.primary : DuxTheme.outlineVariant
        }
    }
}
