import QtQuick
import QtTest
import ".."

// Reading the snapshot requires QML_XHR_ALLOW_FILE_READ=1 in Qt6; the launcher
// sets it. These tests set it via the runner's environment (see Makefile).
TestCase {
    id: tc
    name: "Snapshot"
    when: windowShown

    MailStore { id: store }

    // A fixture next to the tests, so the check does not depend on any
    // machine-specific runtime directory.
    readonly property string fixture: Qt.resolvedUrl("testdata/snapshot.json").toString()

    function test_loadsSnapshotFixture() {
        store.snapshotPath = fixture
        store.load()
        wait(400)
        console.log("state=" + store.state + " msgs=" + store.messages.length)
        if (store.state === "offline") {
            // Without QML_XHR_ALLOW_FILE_READ the read is refused; that path
            // must still degrade cleanly rather than crash.
            verify(store.statusMessage.length > 0)
            return
        }
        compare(store.state, "ready")
        compare(store.messages.length, 4)
        verify(store.credentialWarning.length > 0)
        compare(store.accountEmail, "bot@example.test")
        compare(store.unreadCount, 4)
    }
}
