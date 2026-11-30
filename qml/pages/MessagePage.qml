// MessagePage — the reading pane.
//
// With nothing selected it explains how to pick a message. With a snapshot
// missing it says so. It never renders an empty white box.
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
            title: page.st.current ? page.st.current.subject : "Message"
            subtitle: page.st.current
                      ? DuxTheme.elide(page.st.current.from, 28)
                        + (page.st.current.size > 0
                           ? " · " + page.st.current.size + " bytes" : "")
                      : ""
        }

        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            EmptyState {
                objectName: "emptyState"
                anchors.fill: parent
                visible: !page.st.current
                title: "No message open"
                message: page.st.state === "offline"
                         ? page.st.statusMessage
                         : "Select a message in the inbox to read it here."
                hint: page.st.state === "offline" ? "dmail daemon" : ""
            }

            Flickable {
                id: scroller
                anchors.fill: parent
                visible: page.st.current !== null
                contentWidth: width
                contentHeight: content.implicitHeight + DuxTheme.spacingXl * 2
                clip: true
                boundsBehavior: Flickable.StopAtBounds

                Column {
                    id: content
                    width: scroller.width - DuxTheme.spacingXl * 2
                    x: DuxTheme.spacingXl
                    y: DuxTheme.spacingXl
                    spacing: DuxTheme.spacingM

                    // Meta block.
                    Column {
                        width: parent.width
                        spacing: DuxTheme.spacingXs

                        Text {
                            width: parent.width
                            text: page.st.current ? page.st.current.from : ""
                            color: DuxTheme.text
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontM
                            font.weight: Font.DemiBold
                            elide: Text.ElideRight
                        }
                        Text {
                            width: parent.width
                            visible: page.st.current && page.st.current.fromAddr.length > 0
                            text: page.st.current ? page.st.current.fromAddr : ""
                            color: DuxTheme.textFaint
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontS
                            elide: Text.ElideRight
                        }
                        Text {
                            text: page.st.current && page.st.current.date
                                  ? Qt.formatDateTime(page.st.current.date, "yyyy-MM-dd HH:mm")
                                  : ""
                            color: DuxTheme.textFaint
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontS
                        }
                    }

                    Rectangle {
                        width: parent.width
                        height: 1
                        color: DuxTheme.border
                    }

                    // Attachments.
                    Column {
                        width: parent.width
                        spacing: DuxTheme.spacingS
                        visible: page.st.current
                                 && page.st.current.hasAttachments
                        Text {
                            text: "Attachments"
                            color: DuxTheme.textFaint
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontS
                        }
                        Repeater {
                            model: page.st.attachments
                            delegate: Rectangle {
                                required property var modelData
                                width: content.width
                                height: 26
                                radius: DuxTheme.radiusS
                                color: DuxTheme.surfaceAlt
                                border.width: 1
                                border.color: DuxTheme.border
                                Text {
                                    anchors.left: parent.left
                                    anchors.leftMargin: DuxTheme.spacingM
                                    anchors.verticalCenter: parent.verticalCenter
                                    text: "📎 " + (modelData.filename || "attachment")
                                          + (modelData.content_type ? "  (" + modelData.content_type + ")" : "")
                                    color: DuxTheme.textMuted
                                    font.family: DuxTheme.fontFamily
                                    font.pixelSize: DuxTheme.fontS
                                }
                            }
                        }
                    }

                    // Body.
                    Text {
                        objectName: "bodyText"
                        width: parent.width
                        text: page.st.current ? (page.st.current.preview || "(no preview)")
                                                 : ""
                        color: DuxTheme.text
                        font.family: DuxTheme.fontFamily
                        font.pixelSize: DuxTheme.fontM
                        wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                        lineHeight: 1.4
                    }
                }
            }
        }
    }
}
