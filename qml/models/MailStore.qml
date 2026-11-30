// MailStore — the single data source for every page.
//
// It reads a JSON snapshot written by `dmail ui` (or by the daemon) and exposes
// it as plain properties. Deliberately dependency-free: only QtQuick is
// imported, and the data arrives as a JSON document so the Go side stays the
// only thing that speaks IMAP.
//
// States, in the order a page should render them:
//   "loading"  — snapshot not read yet
//   "ready"    — snapshot loaded, messages present
//   "empty"    — snapshot loaded, mailbox is empty
//   "offline"  — no snapshot: daemon down and no account. Pages must still
//                render, showing `statusMessage`, never a blank window.
//   "error"    — snapshot exists but cannot be parsed; `errorMessage` says why.
import QtQuick

QtObject {
    id: store

    // Path to the JSON snapshot. The launcher sets this from --data; tests set
    // it directly. Empty means "no snapshot", which is the offline case.
    property string snapshotPath: ""

    // --- observable state ------------------------------------------------
    property string state: "loading"
    property string statusMessage: ""
    property string errorMessage: ""

    property string accountEmail: ""
    property string mailbox: "INBOX"
    property int total: 0
    property string source: ""          // "daemon" | "env" | "demo"
    property bool daemonRunning: false

    // Credential backend, surfaced so the Accounts page can warn loudly.
    property string credentialBackend: ""
    property bool credentialSecure: true
    property string credentialWarning: ""

    // Send allowlist, shown by the composer so the user sees the restriction
    // before typing a recipient.
    property string sendAllowlist: ""

    // Messages: [{ uid, subject, from, date, seen, hasAttachments, size, preview }]
    property var messages: []

    // Mailboxes: [{ name, role, roleSource, messages, unseen, uidValidity }].
    // Empty when the snapshot predates folder support or the account is offline.
    property var folders: []
    property bool foldersCached: false
    property string foldersWarning: ""

    // Palette from the snapshot (matugen output or a hand-written file).
    // Empty means DuxTheme keeps its built-in defaults.
    property var theme: ({})

    // Attachments of the currently open message:
    property var attachments: []

    // Selected message, or null when none is open.
    property var current: null

    readonly property int unreadCount: {
        var n = 0
        for (var i = 0; i < messages.length; ++i)
            if (!messages[i].seen) n++
        return n
    }

    readonly property bool hasMessages: messages.length > 0

    // --- loading ---------------------------------------------------------
    // load() reads the snapshot. Called on completion and by tests.
    function load() {
        if (!snapshotPath || snapshotPath.length === 0) {
            _enterOffline("No mail snapshot available. " +
                          "Start the daemon with `dmail daemon` and reopen dmail, " +
                          "or configure an account with `dmail accounts`.")
            return
        }
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function () {
            if (xhr.readyState !== XMLHttpRequest.DONE)
                return
            if (xhr.status !== 0 && xhr.status !== 200) {
                _enterOffline("Could not read the mail snapshot (" + xhr.status + ").")
                return
            }
            try {
                _apply(JSON.parse(xhr.responseText))
            } catch (e) {
                state = "error"
                errorMessage = "The mail snapshot is not valid JSON: " + e
                statusMessage = errorMessage
            }
        }
        xhr.open("GET", snapshotPath)
        try {
            xhr.send()
        } catch (e) {
            _enterOffline("Could not read " + snapshotPath + ": " + e)
        }
    }

    // _enterOffline switches to the degraded view with an explicit reason.
    function _enterOffline(reason) {
        state = "offline"
        statusMessage = reason
        errorMessage = ""
        messages = []
        current = null
        attachments = []
        folders = []
        foldersCached = false
        foldersWarning = ""
        theme = ({})
        total = 0
        accountEmail = ""
        source = ""
        daemonRunning = false
    }

    // _apply loads a parsed snapshot.
    function _apply(doc) {
        if (!doc || typeof doc !== "object") {
            state = "error"
            errorMessage = "The mail snapshot is not an object."
            statusMessage = errorMessage
            return
        }

        accountEmail = doc.account || ""
        mailbox = doc.mailbox || "INBOX"
        total = doc.total || 0
        source = doc.source || ""
        daemonRunning = doc.daemon_running === true

        sendAllowlist = doc.send_allowlist || ""

        var cred = doc.credential || {}
        credentialBackend = cred.kind || ""
        credentialSecure = cred.secure !== false
        credentialWarning = cred.warning || ""

        var list = []
        var raw = doc.messages || []
        for (var i = 0; i < raw.length; ++i) {
            var m = raw[i] || {}
            list.push({
                uid: m.uid || 0,
                subject: m.subject || "(no subject)",
                from: m.from_name || m.from_addr || "(unknown)",
                fromAddr: m.from_addr || "",
                date: m.date ? new Date(m.date) : null,
                seen: m.seen === true,
                hasAttachments: m.has_attachments === true,
                size: m.size || 0,
                preview: m.preview || ""
            })
        }
        messages = list
        current = null
        attachments = []

        var boxes = []
        var rawBoxes = doc.folders || []
        for (var b = 0; b < rawBoxes.length; ++b) {
            var f = rawBoxes[b] || {}
            if (!f.name)
                continue
            boxes.push({
                name: String(f.name),
                role: f.special_use || "",
                roleSource: f.special_use_source || "",
                messages: f.messages || 0,
                unseen: f.unseen || 0,
                uidValidity: f.uid_validity || 0
            })
        }
        folders = boxes
        foldersCached = doc.folders_cached === true
        foldersWarning = doc.folders_warning || ""
        theme = (doc.theme && typeof doc.theme === "object") ? doc.theme : ({})

        if (doc.error) {
            state = "error"
            errorMessage = String(doc.error)
            statusMessage = errorMessage
            return
        }
        if (list.length === 0) {
            state = "empty"
            statusMessage = "No messages in " + mailbox + "."
            return
        }
        state = "ready"
        statusMessage = ""
    }

    // open(uid) selects a message for the reading pane.
    function open(uid) {
        for (var i = 0; i < messages.length; ++i) {
            if (messages[i].uid === uid) {
                current = messages[i]
                attachments = messages[i].attachments || []
                return true
            }
        }
        return false
    }

    // openFirst selects the newest message; used when the page starts.
    function openFirst() {
        if (messages.length === 0)
            return false
        return open(messages[0].uid)
    }

    // demoMessages is the fixture used by --demo and by the QML tests, so the
    // pages can be exercised without a snapshot file at all.
    function loadDemo() {
        _apply({
            account: "bot@example.test",
            mailbox: "INBOX",
            total: 4,
            source: "demo",
            daemon_running: false,
            send_allowlist: "bot@example.test",
            credential: { kind: "file", secure: false,
                          warning: "credentials are stored in a local file, NOT in the keyring" },
            folders: [
                { name: "INBOX", messages: 4, unseen: 3, uid_validity: 1728000001 },
                { name: "Drafts", special_use: "drafts", special_use_source: "name",
                  messages: 0, unseen: 0, uid_validity: 1728000002 },
                { name: "Sent", special_use: "sent", special_use_source: "name",
                  messages: 2, unseen: 0, uid_validity: 1728000003 },
                { name: "Trash", special_use: "trash", special_use_source: "name",
                  messages: 1, unseen: 1, uid_validity: 1728000004 }
            ],
            messages: [
                { uid: 3, subject: "HTML only message", from_name: "王五",
                  from_addr: "wangwu@example.test", date: "2025-11-30T11:05:00+08:00",
                  seen: false, has_attachments: false, size: 296 },
                { uid: 2, subject: "带附件的邮件", from_name: "李四",
                  from_addr: "lisi@example.test", date: "2025-11-30T10:45:00+08:00",
                  seen: false, has_attachments: true, size: 552 },
                { uid: 1, subject: "测试邮件一", from_name: "张三",
                  from_addr: "zhangsan@example.test", date: "2025-11-30T09:15:00+08:00",
                  seen: false, has_attachments: false, size: 210 },
                { uid: 4, subject: "最旧的一封", from_name: "bot",
                  from_addr: "bot@example.test", date: "2025-11-21T08:00:00+08:00",
                  seen: false, has_attachments: false, size: 248 }
            ]
        })
    }

    Component.onCompleted: {
        if (snapshotPath.length > 0)
            load()
    }
}
