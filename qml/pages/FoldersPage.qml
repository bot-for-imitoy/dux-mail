// FoldersPage — mailbox list with roles, counts and guarded deletion.
//
// The snapshot that feeds this page is read-only, so the page never pretends
// to have changed the server. Instead it shows the exact CLI command that
// performs the change and keeps itself busy until the user answers: deletion
// of a folder that still holds mail is a two-step confirmation, never a single
// click.
import QtQuick
import QtQuick.Layouts
import ".."
import "../components"

Item {
    id: page

    property MailStore store: null
    readonly property var st: store ? store : _stub

    MailStore {
        id: _stub
        Component.onCompleted: _stub._enterOffline("No folder data is available to this page.")
    }

    // busy is set while a confirmation is open or a change is pending; the UI
    // must not accept a second destructive click during that window.
    property bool busy: false
    property string pendingName: ""
    property string pendingCommand: ""

    // Emitted when the user confirms. A real client would send this over IPC;
    // the launcher prints it so the operator can run it.
    signal commandRequested(string command)

    function requestDelete(name, messageCount) {
        pendingName = name
        pendingHasMail = messageCount > 0
        pendingCommand = "dmail cli folder-delete " + shellQuote(name)
                   + (messageCount > 0 ? " --yes" : "")
        busy = true
    }

    function cancelDelete() {
        pendingName = ""
        pendingCommand = ""
        pendingHasMail = false
        busy = false
    }

    function confirmDelete() {
        if (!pendingName)
            return
        page.commandRequested(pendingCommand)
        // Stay busy: the change is not applied until the operator runs it.
        busy = true
    }

    function shellQuote(s) {
        return "'" + String(s).replace(/'/g, "'\\''") + "'"
    }

    property bool pendingHasMail: false

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Toolbar {
            Layout.fillWidth: true
            title: "Folders"
            subtitle: {
                if (!page.st)
                    return "not connected"
                if (page.st.foldersWarning.length > 0)
                    return page.st.foldersWarning
                var n = page.st.folders.length
                if (n === 0)
                    return "no mailboxes reported"
                return n + (n === 1 ? " mailbox" : " mailboxes")
                    + (page.st.foldersCached ? " (cached)" : "")
            }
        }

        // Offline / empty explanation, never a blank rectangle.
        EmptyState {
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.st.folders.length === 0
            title: page.st.state === "offline" ? "Not connected" : "No mailboxes"
            message: page.st.state === "offline"
                     ? "Start the daemon with `dmail daemon --background`, then reopen this page."
                     : "The account reported no mailboxes. INBOX should always exist; check the server's IMAP settings."
            hint: page.st.foldersWarning
        }

        ListView {
            id: listView
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.st.folders.length > 0
            clip: true
            model: page.st.folders

            delegate: Rectangle {
                required property var modelData
                required property int index

                width: listView.width
                height: DuxTheme.rowHeight
                color: (index % 2 === 0) ? DuxTheme.background : DuxTheme.surface

                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: DuxTheme.spacingL
                    anchors.rightMargin: DuxTheme.spacingL
                    spacing: DuxTheme.spacingM

                    Text {
                        Layout.preferredWidth: 220
                        text: modelData.name
                        color: DuxTheme.text
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontM
                        elide: Text.ElideMiddle
                    }

                    // Role badge: only shown when a role was resolved.
                    Rectangle {
                        visible: modelData.role.length > 0
                        Layout.preferredWidth: roleText.implicitWidth + DuxTheme.spacingL
                        Layout.preferredHeight: 18
                        radius: DuxTheme.radiusS
                        color: DuxTheme.surfaceAlt
                        border.color: DuxTheme.border
                        border.width: 1

                        Text {
                            id: roleText
                            anchors.centerIn: parent
                            text: modelData.role
                            color: DuxTheme.accent
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontS
                        }
                    }

                    Item { Layout.fillWidth: true }

                    Text {
                        text: modelData.messages + " msg"
                              + (modelData.unseen > 0 ? " · " + modelData.unseen + " new" : "")
                        color: DuxTheme.textMuted
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontS
                    }

                    Text {
                        text: "uidvalidity " + modelData.uidValidity
                        color: DuxTheme.textFaint
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontS
                    }

                    // INBOX is refused by the daemon; do not offer the button.
                    Rectangle {
                        visible: modelData.name.toUpperCase() !== "INBOX"
                        Layout.preferredWidth: deleteLabel.implicitWidth + DuxTheme.spacingL
                        Layout.preferredHeight: 20
                        radius: DuxTheme.radiusS
                        color: deleteArea.containsMouse ? DuxTheme.surfaceHover : "transparent"
                        border.color: DuxTheme.border
                        border.width: 1

                        Text {
                            id: deleteLabel
                            anchors.centerIn: parent
                            text: "delete"
                            color: DuxTheme.textMuted
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontS
                        }

                        MouseArea {
                            id: deleteArea
                            anchors.fill: parent
                            hoverEnabled: true
                            enabled: !page.busy
                            cursorShape: Qt.PointingHandCursor
                            onClicked: page.requestDelete(modelData.name, modelData.messages)
                        }
                    }
                }

                Rectangle {
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.bottom: parent.bottom
                    height: 1
                    color: DuxTheme.border
                }
            }
        }
    }

    // --- confirmation overlay ---------------------------------------------
    Rectangle {
        id: overlay
        anchors.fill: parent
        visible: page.pendingName.length > 0
        color: Qt.rgba(0, 0, 0, 0.55)

        Rectangle {
            anchors.centerIn: parent
            width: Math.min(parent.width - 80, 460)
            height: dialogColumn.implicitHeight + DuxTheme.spacingXl * 2
            radius: DuxTheme.radiusM
            color: DuxTheme.surface
            border.color: DuxTheme.border
            border.width: 1

            Column {
                id: dialogColumn
                anchors.centerIn: parent
                width: parent.width - DuxTheme.spacingXl * 2
                spacing: DuxTheme.spacingM

                Text {
                    width: parent.width
                    text: "Delete \"" + page.pendingName + "\"?"
                    color: DuxTheme.text
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontL
                    font.weight: Font.DemiBold
                    wrapMode: Text.Wrap
                }

                Text {
                    width: parent.width
                    visible: page.pendingHasMail
                    text: "This folder still holds mail. Deleting it destroys those messages and cannot be undone."
                    color: DuxTheme.danger
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontM
                    wrapMode: Text.Wrap
                }

                Text {
                    width: parent.width
                    text: "Runs:"
                    color: DuxTheme.textFaint
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontS
                }

                Rectangle {
                    width: parent.width
                    height: commandText.implicitHeight + DuxTheme.spacingL
                    radius: DuxTheme.radiusS
                    color: DuxTheme.background

                    Text {
                        id: commandText
                        anchors.centerIn: parent
                        width: parent.width - DuxTheme.spacingL
                        text: page.pendingCommand
                        color: DuxTheme.text
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontS
                        wrapMode: Text.Wrap
                    }
                }

                Row {
                    width: parent.width
                    spacing: DuxTheme.spacingM
                    layoutDirection: Qt.RightToLeft

                    Rectangle {
                        width: confirmLabel.implicitWidth + DuxTheme.spacingXl
                        height: 28
                        radius: DuxTheme.radiusS
                        color: DuxTheme.danger

                        Text {
                            id: confirmLabel
                            anchors.centerIn: parent
                            text: "Delete folder"
                            color: DuxTheme.accentText
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontM
                        }

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            onClicked: page.confirmDelete()
                        }
                    }

                    Rectangle {
                        width: cancelLabel.implicitWidth + DuxTheme.spacingXl
                        height: 28
                        radius: DuxTheme.radiusS
                        color: cancelArea.containsMouse ? DuxTheme.surfaceHover : DuxTheme.surfaceAlt

                        Text {
                            id: cancelLabel
                            anchors.centerIn: parent
                            text: "Cancel"
                            color: DuxTheme.text
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontM
                        }

                        MouseArea {
                            id: cancelArea
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onClicked: page.cancelDelete()
                        }
                    }
                }
            }
        }
    }
}
