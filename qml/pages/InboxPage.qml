// InboxPage — the message list.
//
// Renders three honest states:
//   ready   -> the list
//   empty   -> "no messages" with the mailbox name
//   offline -> a clear explanation and a hint, never a blank rectangle
import QtQuick
import QtQuick.Layouts
import ".."
import "../components"

Item {
    id: page

    // Pages never fail to render. `store` is optional, and `st` resolves to an
    // offline stub until a real store is assigned, so every binding below is
    // valid even during construction and in the "no account" case.
    property MailStore store: null
    readonly property var st: store ? store : _stub

    MailStore {
        id: _stub
        Component.onCompleted: _stub._enterOffline("No mail data is available to this page.")
    }
    property int selectedUid: 0
    signal messageSelected(int uid)

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Toolbar {
            Layout.fillWidth: true
            title: "Inbox"
            subtitle: {
                if (page.st.state === "offline")
                    return "not connected"
                var parts = []
                parts.push(page.st.mailbox)
                if (page.st.total > 0)
                    parts.push(page.st.total + " total")
                if (page.st.unreadCount > 0)
                    parts.push(page.st.unreadCount + " unread")
                if (page.st.source.length > 0)
                    parts.push("via " + page.st.source)
                return parts.join(" · ")
            }
        }

        WarningBanner {
            Layout.fillWidth: true
            Layout.leftMargin: DuxTheme.spacingL
            Layout.rightMargin: DuxTheme.spacingL
            Layout.topMargin: DuxTheme.spacingM
            visible: !page.st.credentialSecure && page.st.credentialWarning.length > 0
            text: "Passwords are not in the system keyring"
            detail: page.st.credentialWarning
        }

        // --- body ---------------------------------------------------------
        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            // Degraded / empty states.
            EmptyState {
                objectName: "emptyState"
                anchors.fill: parent
                visible: page.st.state !== "ready"
                isError: page.st.state === "error"
                title: {
                    switch (page.st.state) {
                    case "offline": return "Not connected"
                    case "error": return "Could not load mail"
                    case "empty": return "No messages"
                    default: return "Loading…"
                    }
                }
                message: page.st.statusMessage
                hint: page.st.state === "offline"
                      ? "dmail daemon\n# then reopen the mail window"
                      : ""
            }

            // The list.
            ListView {
                id: list
                objectName: "mailList"
                anchors.fill: parent
                anchors.margins: DuxTheme.spacing8
                visible: page.st.state === "ready"
                clip: true
                model: page.st.messages
                boundsBehavior: Flickable.StopAtBounds

                delegate: MailRow {
                    required property var modelData
                    width: list.width
                    message: modelData
                    selected: modelData.uid === page.selectedUid
                    onClicked: function (uid) {
                        page.selectedUid = uid
                        page.messageSelected(uid)
                    }
                }
            }
        }
    }
}
