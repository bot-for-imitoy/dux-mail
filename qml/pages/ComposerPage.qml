// ComposerPage — write and send a message.
//
// The page is deliberately conservative: it shows the send allowlist and the
// confirmation requirement at all times, and the send button is disabled until
// the message is both allowed and explicitly confirmed. The actual delivery
// goes through the daemon's IPC `send` method, which enforces the same rules
// again — the UI is a hint, not the security boundary.
import QtQuick
import QtQuick.Layouts
import ".."
import "../components"

Item {
    id: page

    // Optional store: the composer works without one, but cannot know the
    // allowlist, so it falls back to the built-in default text.
    property MailStore store: null
    readonly property var st: store ? store : _stub
    MailStore {
        id: _stub
        Component.onCompleted: _stub._enterOffline("No mail data is available to this page.")
    }

    // The allowlist text shown to the user. The daemon supplies the real one;
    // this default matches config.DefaultSendAllowlist.
    readonly property string allowlistText: st.sendAllowlist.length > 0
                                            ? st.sendAllowlist
                                            : "bot@imitoy.top (built-in default)"

    // Field state.
    property string to: ""
    property string subject: ""
    property string body: ""
    property bool confirmed: false

    readonly property bool allowlisted: {
        if (to.trim().length === 0)
            return false
        var list = allowlistText.toLowerCase()
        var addrs = to.toLowerCase().split(/[,;]/)
        for (var i = 0; i < addrs.length; ++i) {
            var a = addrs[i].trim()
            if (a.length === 0)
                continue
            if (list.indexOf(a) < 0)
                return false
        }
        return true
    }

    readonly property bool canSend: allowlisted && confirmed
                                    && subject.trim().length > 0

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Toolbar {
            Layout.fillWidth: true
            title: "Compose"
            subtitle: "sends through the dmail daemon"
        }

        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            ColumnLayout {
                anchors.fill: parent
                anchors.margins: DuxTheme.spacingXl
                spacing: DuxTheme.spacingM

                // --- safety notices ---------------------------------------
                Text {
                    objectName: "allowlistNotice"
                    Layout.fillWidth: true
                    text: "Allowed recipients: " + page.allowlistText
                    color: DuxTheme.textMuted
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontS
                    wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                }

                Text {
                    objectName: "confirmNotice"
                    Layout.fillWidth: true
                    text: "Sending requires explicit confirmation. "
                          + "Review the message, then tick the box below."
                    color: DuxTheme.warning
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontS
                    wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                }

                WarningBanner {
                    objectName: "nonAllowlistedWarning"
                    Layout.fillWidth: true
                    isError: true
                    visible: page.to.trim().length > 0 && !page.allowlisted
                    text: "Recipient is not on the allowlist"
                    detail: "dmail will refuse to send to an address outside "
                            + page.allowlistText
                            + ". Widen the list with DUXMAIL_SEND_ALLOWLIST."
                }

                // --- fields -----------------------------------------------
                TextField {
                    objectName: "toField"
                    Layout.fillWidth: true
                    label: "To"
                    text: page.to
                    placeholder: "you@example.com"
                    onEdited: function (v) { page.to = v }
                }

                TextField {
                    objectName: "subjectField"
                    Layout.fillWidth: true
                    label: "Subject"
                    text: page.subject
                    placeholder: "(no subject)"
                    onEdited: function (v) { page.subject = v }
                }

                // Body.
                Rectangle {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    color: DuxTheme.surfaceAlt
                    radius: DuxTheme.radiusS
                    border.width: 1
                    border.color: DuxTheme.border

                    Flickable {
                        anchors.fill: parent
                        anchors.margins: DuxTheme.spacingM
                        contentWidth: width
                        contentHeight: bodyText.implicitHeight
                        clip: true
                        TextEdit {
                            id: bodyText
                            objectName: "bodyField"
                            width: parent.width
                            text: page.body
                            color: DuxTheme.text
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontM
                            wrapMode: TextEdit.WrapAtWordBoundaryOrAnywhere
                            onTextChanged: page.body = text
                            Text {
                                visible: bodyText.text.length === 0
                                text: "Write your message…"
                                color: DuxTheme.textFaint
                                font.family: DuxTheme.fontFamily
                                font.pixelSize: DuxTheme.fontM
                            }
                        }
                    }
                }

                // --- confirmation -----------------------------------------
                RowLayout {
                    Layout.fillWidth: true
                    spacing: DuxTheme.spacingM

                    Rectangle {
                        objectName: "confirmCheckbox"
                        width: 16
                        height: 16
                        radius: DuxTheme.radiusS
                        color: page.confirmed ? DuxTheme.accent : "transparent"
                        border.width: 1
                        border.color: page.confirmed ? DuxTheme.accent : DuxTheme.border

                        Text {
                            anchors.centerIn: parent
                            visible: page.confirmed
                            text: "✓"
                            color: DuxTheme.accentText
                            font.pixelSize: DuxTheme.fontS
                        }

                        MouseArea {
                            anchors.fill: parent
                            anchors.margins: -6
                            cursorShape: Qt.PointingHandCursor
                            onClicked: page.confirmed = !page.confirmed
                        }
                    }

                    Text {
                        Layout.fillWidth: true
                        text: "I have reviewed this message and want to send it"
                        color: DuxTheme.textMuted
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontS
                    }

                    Rectangle {
                        objectName: "sendButton"
                        width: 96
                        height: 28
                        radius: DuxTheme.radiusS
                        color: page.canSend ? DuxTheme.accent : DuxTheme.surfaceAlt
                        border.width: 1
                        border.color: page.canSend ? DuxTheme.accent : DuxTheme.border

                        Text {
                            anchors.centerIn: parent
                            text: "Send"
                            color: page.canSend ? DuxTheme.accentText : DuxTheme.textFaint
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontS
                            font.weight: Font.DemiBold
                        }

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: page.canSend ? Qt.PointingHandCursor : Qt.ArrowCursor
                            onClicked: {
                                if (!page.canSend)
                                    return
                                page.sent(page.to, page.subject, page.body)
                            }
                        }
                    }
                }

                // A local, honest note about what is not wired up yet.
                Text {
                    Layout.fillWidth: true
                    text: "Note: delivery is performed by the daemon when "
                          + "\"send\" is enabled in this build; the button only "
                          + "raises the request."
                    color: DuxTheme.textFaint
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontS
                    wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                }
            }
        }
    }

    signal sent(string to, string subject, string body)
}
