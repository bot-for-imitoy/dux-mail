// AccountsPage — account inventory and the credential-backend warning.
//
// This page is the one place a user can learn that their password is NOT in
// the keyring, so the warning is rendered prominently rather than as a grey
// footnote.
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

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Toolbar {
            Layout.fillWidth: true
            title: "Accounts"
            subtitle: page.st.accountEmail.length > 0
                      ? page.st.accountEmail
                      : "no account configured"
        }

        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            EmptyState {
                objectName: "emptyState"
                anchors.fill: parent
                visible: page.st.accountEmail.length === 0
                title: "No account configured"
                message: page.st.state === "offline"
                         ? page.st.statusMessage
                         : "Add an account so dmail can connect to your mail server."
                hint: "dmail accounts list\ndmail accounts set-password you@example.com --stdin"
            }

            Flickable {
                anchors.fill: parent
                visible: page.st.accountEmail.length > 0
                contentWidth: width
                contentHeight: body.implicitHeight + DuxTheme.spacingXl * 2
                clip: true
                boundsBehavior: Flickable.StopAtBounds

                Column {
                    id: body
                    width: parent.width - DuxTheme.spacingXl * 2
                    x: DuxTheme.spacingXl
                    y: DuxTheme.spacingXl
                    spacing: DuxTheme.spacingL

                    SectionHeader {
                        width: parent.width
                        title: "This device"
                        subtitle: "connection and storage"
                    }

                    // Key/value rows.
                    Column {
                        width: parent.width
                        spacing: DuxTheme.spacingM

                        Repeater {
                            model: [
                                { k: "Account", v: page.st.accountEmail },
                                { k: "Mailbox", v: page.st.mailbox },
                                { k: "Data source", v: page.st.source.length > 0 ? page.st.source : "—" },
                                { k: "Daemon", v: page.st.daemonRunning ? "running" : "not running" },
                                { k: "Credential store", v: page.st.credentialBackend.length > 0
                                                          ? page.st.credentialBackend : "—" }
                            ]
                            delegate: RowLayout {
                                required property var modelData
                                width: body.width
                                Text {
                                    Layout.preferredWidth: 130
                                    text: modelData.k
                                    color: DuxTheme.outline
                                    font.family: DuxTheme.fontFamily
                                    font.pixelSize: DuxTheme.fontLabelSmall
                                    font.weight: DuxTheme.weightMedium
                                }
                                Text {
                                    Layout.fillWidth: true
                                    text: modelData.v
                                    color: DuxTheme.m3.onSurface
                                    font.family: DuxTheme.fontFamily
                                    font.pixelSize: DuxTheme.fontBodyMedium
                                    elide: Text.ElideRight
                                }
                            }
                        }
                    }

                    // The credential warning, sized to be impossible to miss.
                    WarningBanner {
                        objectName: "credentialBanner"
                        width: parent.width
                        text: "Passwords are stored unencrypted"
                        detail: page.st.credentialWarning.length > 0
                                ? page.st.credentialWarning
                                  + "\nAnyone who can read that file, or root, can read the passwords in plain text."
                                : ""
                        visible: !page.st.credentialSecure
                                 && page.st.credentialWarning.length > 0
                    }

                    SectionHeader {
                        width: parent.width
                        title: "Coming in later phases"
                        subtitle: "these actions are not wired up yet"
                    }

                    Text {
                        width: parent.width
                        text: "• Sign in to another account\n"
                              + "• Send mail and add attachments\n"
                              + "• Change the stored password from here"
                        color: DuxTheme.m3.onSurfaceVariant
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontS
                        lineHeight: 1.5
                    }
                }
            }
        }
    }
}
