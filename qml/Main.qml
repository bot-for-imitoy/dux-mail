// Main — the window shell: sidebar + page stack.
//
// The launcher (`dmail ui`) sets `store.snapshotPath` before this loads. With
// no snapshot the pages still come up and show an offline explanation, which is
// what makes `dmail ui` safe to launch on a machine with no account.
import QtQuick
import QtQuick.Layouts
import "."
import "pages"
import "components"

Window {
    id: window
    width: 900
    height: 600
    minimumWidth: 560
    minimumHeight: 360
    visible: true
    title: "dux-mail" + (store.accountEmail.length > 0 ? " — " + store.accountEmail : "")

    color: DuxTheme.surface

    // The launcher passes the snapshot path via --data <path>; --demo uses the
    // built-in fixture. With neither, the pages render their offline state.
    readonly property string _snapshotArg: _argValue("--data")
    readonly property bool _demoMode: Qt.application.arguments.indexOf("--demo") >= 0

    // A Quickshell host cannot pass arguments through, so it generates a config
    // that sets these instead. Both renderers therefore show the same thing.
    property string snapshotPath: ""
    property bool demoMode: false

    // applyTheme copies a palette (from the snapshot) into DuxTheme. Doing it
    // here rather than defaulting colours per page is what keeps every page
    // free of hardcoded colours while still following matugen.
    function applyTheme() {
        if (store.theme && typeof store.theme === "object")
            DuxTheme.applyPalette(store.theme)
    }

    function _argValue(flag) {
        var args = Qt.application.arguments
        var i = args.indexOf(flag)
        return (i >= 0 && i + 1 < args.length) ? args[i + 1] : ""
    }

    MailStore {
        id: store
        snapshotPath: window.snapshotPath.length > 0
                      ? window.snapshotPath
                      : (window._demoMode ? "" : window._snapshotArg)
    }

    Connections {
        target: store
        function onThemeChanged() { window.applyTheme() }
    }

    Component.onCompleted: {
        if (window.snapshotPath.length === 0 && (window.demoMode || window._demoMode))
            store.loadDemo()
        window.applyTheme()
    }

    // An explicit background layer rather than relying on Window.color: the
    // theme can then be grabbed/screenshotted (and it keeps the palette in one
    // place even if the window colour is overridden by a host).
    Rectangle {
        anchors.fill: parent
        color: DuxTheme.surface
        z: -1
    }

    RowLayout {
        anchors.fill: parent
        spacing: 0

        // --- sidebar ------------------------------------------------------
        Rectangle {
            Layout.preferredWidth: DuxTheme.sidebarWidth
            Layout.fillHeight: true
            color: DuxTheme.surfaceContainerLow

            Rectangle {
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.bottom: parent.bottom
                width: 1
                color: DuxTheme.surfaceContainerHigh
            }

            Column {
                anchors.fill: parent
                anchors.margins: DuxTheme.spacingM
                spacing: DuxTheme.spacingXs

                Text {
                    width: parent.width
                    height: 44
                    text: "dux-mail"
                    color: DuxTheme.m3.onSurface
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontL
                    font.weight: Font.DemiBold
                    verticalAlignment: Text.AlignVCenter
                }

                Repeater {
                    model: [
                        { label: "Inbox", page: 0 },
                        { label: "Message", page: 1 },
                        { label: "Compose", page: 2 },
                        { label: "Folders", page: 4 },
                        { label: "Accounts", page: 3 }
                    ]
                    delegate: Rectangle {
                        required property var modelData
                        width: parent.width
                        height: DuxTheme.rowHeight
                        radius: DuxTheme.cornerMedium
                        color: stack.currentIndex === modelData.page
                               ? DuxTheme.secondaryContainer : "transparent"

                        Text {
                            anchors.left: parent.left
                            anchors.leftMargin: DuxTheme.spacingM
                            anchors.verticalCenter: parent.verticalCenter
                            text: modelData.label
                            color: stack.currentIndex === modelData.page
                                   ? DuxTheme.m3.onSecondaryContainer : DuxTheme.m3.onSurfaceVariant
                            font.family: DuxTheme.fontFamily
                            font.pixelSize: DuxTheme.fontM
                        }

                        MouseArea {
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            onClicked: stack.currentIndex = modelData.page
                        }
                    }
                }

                Item { width: 1; height: parent.height - 220 }

                // Offline indicator, bottom of the sidebar.
                Text {
                    width: parent.width
                    visible: store.state === "offline"
                    text: "● offline"
                    color: DuxTheme.secondary
                    font.family: DuxTheme.fontFamily
                    font.pixelSize: DuxTheme.fontS
                }
            }
        }

        // --- page stack ---------------------------------------------------
        StackLayout {
            id: stack
            Layout.fillWidth: true
            Layout.fillHeight: true
            currentIndex: 0

            InboxPage {
                store: store
                onMessageSelected: function (uid) {
                    store.open(uid)
                    stack.currentIndex = 1
                }
            }
            MessagePage {
                store: store
            }
            ComposerPage {
                store: store
            }
            AccountsPage {
                store: store
            }
            FoldersPage {
                store: store
            }
        }
    }
}
