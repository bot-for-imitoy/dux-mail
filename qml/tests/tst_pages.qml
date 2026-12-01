import QtQuick
import QtQuick.Layouts
import QtTest
import ".."
import "../pages"
import "../components"

// Pages are attached to a real, visible Window: `visible` only resolves to
// true inside a shown window, and grabToImage needs a rendered scene.
TestCase {
    id: testCase
    name: "Pages"
    when: windowShown

    MailStore { id: store }

    Window {
        id: host
        width: 640
        height: 420
        visible: true
        color: DuxTheme.background
    }

    function init() {
        store.snapshotPath = ""
        store._enterOffline("No mail snapshot available.")
    }

    function makePage(path) {
        var component = Qt.createComponent(path, Component.PreferSynchronous)
        if (component.status !== Component.Ready) {
            fail("could not load " + path + ": " + component.errorString())
            return null
        }
        var page = component.createObject(host.contentItem, { "store": store })
        if (!page) {
            fail("could not instantiate " + path)
            return null
        }
        page.width = host.contentItem.width
        page.height = host.contentItem.height
        wait(60)
        return page
    }

    // --- theme ------------------------------------------------------------
    function test_themeExposesPaletteAndMetrics() {
        compare(typeof DuxTheme.background, "object")
        verify(DuxTheme.spacingM > 0)
        compare(DuxTheme.elide("abcdefghij", 5), "abcd…")
        // dark palette -> light text
        compare(DuxTheme.readableTextOn(DuxTheme.background), DuxTheme.text)
    }

    function test_shortDate() {
        var now = new Date()
        compare(DuxTheme.shortDate(now), "now")
        compare(DuxTheme.shortDate(new Date(now.getTime() - 120000)), "2m")
        compare(DuxTheme.shortDate(new Date(now.getTime() - 2 * 3600000)), "2h")
    }

    // --- inbox ------------------------------------------------------------
    function test_inboxOfflineShowsExplanation() {
        var page = makePage("../pages/InboxPage.qml")
        compare(store.state, "offline")
        verify(store.statusMessage.length > 0)

        var empty = findChild(page, "emptyState")
        verify(empty !== null, "offline inbox must show an EmptyState")
        verify(empty.visible)
        compare(empty.title, "Not connected")
        verify(empty.message.length > 0)

        var list = findChild(page, "mailList")
        verify(list !== null)
        verify(!list.visible, "list must be hidden while offline")
        page.destroy()
    }

    function test_inboxReadyShowsList() {
        store.loadDemo()
        var page = makePage("../pages/InboxPage.qml")
        compare(store.state, "ready")
        compare(store.messages.length, 4)

        var list = findChild(page, "mailList")
        verify(list !== null)
        verify(list.visible)
        compare(list.count, 4)

        var empty = findChild(page, "emptyState")
        verify(!empty.visible, "empty state must be hidden once messages load")
        page.destroy()
    }

    // --- pixel assertions ------------------------------------------------
    // grabImage renders the item into an image we can sample directly. A blank
    // page yields one colour; a rendered one yields many. This is the cheap
    // equivalent of a screenshot check, and it needs no files on disk.
    function colourSurvey(item) {
        var img = grabImage(item)
        var counts = {}
        var total = 0
        for (var y = 4; y < img.height; y += 11) {
            for (var x = 4; x < img.width; x += 11) {
                var px = img.pixel(x, y)
                var key = px.r.toFixed(2) + "," + px.g.toFixed(2) + "," + px.b.toFixed(2)
                counts[key] = (counts[key] || 0) + 1
                total++
            }
        }
        return { distinct: Object.keys(counts).length, total: total, counts: counts }
    }

    // fractionOf returns how many samples match a colour, as a ratio.
    function fractionOf(survey, colour) {
        var key = colour.r.toFixed(2) + "," + colour.g.toFixed(2) + "," + colour.b.toFixed(2)
        return (survey.counts[key] || 0) / survey.total
    }

    function test_inboxRendersNonBlankPixels() {
        store.loadDemo()
        var page = makePage("../pages/InboxPage.qml")
        wait(80)
        var survey = colourSurvey(page)
        console.log("inbox survey: samples=" + survey.total + " distinct=" + survey.distinct)
        verify(survey.total > 500, "expected a full page of samples")
        verify(survey.distinct >= 5,
               "a rendered page paints several colours, got " + survey.distinct)

        // The theme background must dominate: this catches an all-white or
        // fully transparent render, which a bare "distinct colours" check misses.
        var bgFraction = fractionOf(survey, DuxTheme.background)
        console.log("inbox background fraction: " + bgFraction.toFixed(3))
        verify(bgFraction > 0.05, "background colour should cover a visible share")
        page.destroy()
    }

    function test_offlinePageIsNotBlank() {
        // The degraded view must paint text, not an empty rectangle.
        var page = makePage("../pages/InboxPage.qml")
        wait(80)
        var survey = colourSurvey(page)
        console.log("offline survey: samples=" + survey.total + " distinct=" + survey.distinct)
        verify(survey.distinct >= 4,
               "offline view should still paint text and chrome, got " + survey.distinct)
        page.destroy()
    }

    function test_accountsWarningPaintsWarningColour() {
        store.loadDemo()
        var page = makePage("../pages/AccountsPage.qml")
        wait(80)
        var survey = colourSurvey(page)
        // The banner tints the surface with the warning hue; the tint must show
        // up somewhere in the sampled colours.
        var found = false
        for (var key in survey.counts) {
            var parts = key.split(",")
            var r = parseFloat(parts[0]), g = parseFloat(parts[1]), b = parseFloat(parts[2])
            // warning #e0af68 is warm: red clearly above blue.
            if (r > 0.45 && r < 0.98 && r > b + 0.12 && g > b) {
                found = true
                break
            }
        }
        verify(found, "the credential warning should paint a warm accent")
        page.destroy()
    }

    // --- message ----------------------------------------------------------
    function test_messagePageWithoutSelection() {
        store.loadDemo()
        var page = makePage("../pages/MessagePage.qml")
        var empty = findChild(page, "emptyState")
        verify(empty !== null)
        verify(empty.visible, "message page should prompt for a selection")
        page.destroy()
    }

    function test_messagePageRendersBody() {
        store.loadDemo()
        store.open(2)
        var page = makePage("../pages/MessagePage.qml")
        var body = findChild(page, "bodyText")
        verify(body !== null)
        compare(body.text.length > 0, true)
        page.destroy()
    }

    // --- composer ---------------------------------------------------------
    function test_composerShowsAllowlistAndConfirmation() {
        store.loadDemo()
        var page = makePage("../pages/ComposerPage.qml")

        var allow = findChild(page, "allowlistNotice")
        verify(allow !== null, "composer must show the allowlist")
        verify(allow.text.indexOf(store.sendAllowlist) >= 0,
               "allowlist notice should name the permitted address: " + allow.text)

        var confirm = findChild(page, "confirmNotice")
        verify(confirm !== null, "composer must state that sending needs confirmation")
        verify(confirm.text.toLowerCase().indexOf("confirm") >= 0)
        page.destroy()
    }

    function test_composerRejectsNonAllowlistedRecipient() {
        store.loadDemo()
        var page = makePage("../pages/ComposerPage.qml")

        page.to = "stranger@example.com"
        wait(30)
        var warning = findChild(page, "nonAllowlistedWarning")
        verify(warning !== null, "composer needs a non-allowlist warning")
        verify(warning.visible, "an off-list recipient must raise the warning")
        verify(!page.canSend, "sending must be blocked for an off-list recipient")

        // An allowed recipient clears it, but confirmation is still required.
        page.to = store.sendAllowlist
        page.subject = "hello"
        wait(30)
        verify(!warning.visible)
        verify(!page.canSend, "confirmation is still required")
        page.confirmed = true
        wait(30)
        verify(page.canSend, "allowed + subject + confirmed should enable sending")
        page.destroy()
    }

    function test_composerRendersNonBlankPixels() {
        store.loadDemo()
        var page = makePage("../pages/ComposerPage.qml")
        var survey = colourSurvey(page)
        console.log("composer survey: samples=" + survey.total + " distinct=" + survey.distinct)
        verify(survey.distinct >= 5, "composer should paint a full form")
        page.destroy()
    }

    // --- accounts ---------------------------------------------------------
    function test_accountsPageShowsCredentialWarning() {
        store.loadDemo()
        var page = makePage("../pages/AccountsPage.qml")
        var banner = findChild(page, "credentialBanner")
        verify(banner !== null, "accounts page must expose the credential banner")
        verify(banner.visible, "file backend must surface a warning")
        verify(banner.detail.length > 0, "warning must explain the risk")
        page.destroy()
    }

    function test_accountsPageOffline() {
        var page = makePage("../pages/AccountsPage.qml")
        var empty = findChild(page, "emptyState")
        verify(empty !== null)
        verify(empty.visible)
        page.destroy()
    }

    // --- M3 token layer ---------------------------------------------------
    // Contrast roles (M3 "on-*") live in DuxTheme.m3 because QML reserves the
    // onX spelling for signal handlers.
    function token(name) {
        if (name.indexOf("on") === 0 && name !== "outline" && name !== "outlineVariant")
            return DuxTheme.m3[name]
        return DuxTheme[name]
    }

    function test_m3RolesAreCompleteAndLayered() {
        var roles = ["primary", "onPrimary", "primaryContainer", "onPrimaryContainer",
                     "secondary", "onSecondary", "secondaryContainer", "onSecondaryContainer",
                     "tertiary", "onTertiary", "error", "onError", "errorContainer", "onErrorContainer",
                     "surface", "onSurface", "surfaceVariant", "onSurfaceVariant",
                     "surfaceContainerLowest", "surfaceContainerLow", "surfaceContainer",
                     "surfaceContainerHigh", "surfaceContainerHighest",
                     "outline", "outlineVariant"]
        for (var i = 0; i < roles.length; ++i) {
            var c = token(roles[i])
            verify(c !== undefined, "missing role " + roles[i])
            var text = String(c)
            verify(text.length >= 7 && text.charAt(0) === "#",
                   "role " + roles[i] + " is not a colour: " + text)
        }
        // The five container levels must actually differ: that layering is what
        // replaces borders.
        var containers = [DuxTheme.surfaceContainerLowest, DuxTheme.surfaceContainerLow,
                          DuxTheme.surfaceContainer, DuxTheme.surfaceContainerHigh,
                          DuxTheme.surfaceContainerHighest]
        for (var a = 0; a < containers.length; ++a) {
            for (var b = a + 1; b < containers.length; ++b) {
                verify(String(containers[a]) !== String(containers[b]),
                       "surfaceContainer levels " + a + " and " + b + " are identical")
            }
        }
        compare(String(DuxTheme.surfaceContainer), String(DuxTheme.surfaceContainer),
                "surfaceContainer is stable")
    }

    function test_legacyAliasesMapToM3() {
        compare(String(DuxTheme.background), String(DuxTheme.surface))
        compare(String(DuxTheme.surfaceAlt), String(DuxTheme.surfaceContainerHigh))
        compare(String(DuxTheme.surfaceHover), String(DuxTheme.surfaceContainerHighest))
        compare(String(DuxTheme.border), String(DuxTheme.outlineVariant))
        compare(String(DuxTheme.text), String(DuxTheme.m3.onSurface))
        compare(String(DuxTheme.textMuted), String(DuxTheme.m3.onSurfaceVariant))
        compare(String(DuxTheme.textFaint), String(DuxTheme.outline))
        compare(String(DuxTheme.accent), String(DuxTheme.primary))
        compare(String(DuxTheme.accentText), String(DuxTheme.m3.onPrimary))
        compare(String(DuxTheme.danger), String(DuxTheme.error))
    }

    function test_shapeTypeAndGridTokens() {
        verify(DuxTheme.cornerExtraSmall === 4)
        verify(DuxTheme.cornerSmall === 8)
        verify(DuxTheme.cornerMedium === 12)
        verify(DuxTheme.cornerLarge === 16)
        verify(DuxTheme.cornerExtraLarge === 28)
        verify(DuxTheme.pillRadius(40) === 20, "pill radius is half the height")

        var spacings = [DuxTheme.spacing4, DuxTheme.spacing8, DuxTheme.spacing12,
                        DuxTheme.spacing16, DuxTheme.spacing24, DuxTheme.spacing32]
        for (var i = 0; i < spacings.length; ++i) {
            verify(spacings[i] % 4 === 0, "spacing " + spacings[i] + " off the 4dp grid")
            if (i > 0)
                verify(spacings[i] > spacings[i - 1], "spacing scale must ascend")
        }
        compare(DuxTheme.spacingXs, 4)
        compare(DuxTheme.spacingM, 12)

        verify(DuxTheme.fontTitleLarge === 22 && DuxTheme.fontTitleMedium === 16)
        verify(DuxTheme.fontBodyLarge === 16 && DuxTheme.fontBodyMedium === 14)
        verify(DuxTheme.fontLabelLarge === 14 && DuxTheme.fontLabelSmall === 11)
        verify(DuxTheme.weightMedium === Font.Medium, "M3 medium weight is 500")
        verify(DuxTheme.rowHeight >= 56, "M3 list rows are at least 56dp")
    }

    function test_elevationUsesContainerTints() {
        compare(String(DuxTheme.surfaceForElevation(0)), String(DuxTheme.surfaceContainer))
        compare(String(DuxTheme.surfaceForElevation(1)), String(DuxTheme.surfaceContainerLow))
        compare(String(DuxTheme.surfaceForElevation(2)), String(DuxTheme.surfaceContainerHigh))
        compare(String(DuxTheme.surfaceForElevation(3)), String(DuxTheme.surfaceContainerHighest))
        verify(DuxTheme.shadowOpacity(0) === 0, "level 0 means no shadow")
        verify(DuxTheme.shadowOpacity(3) > DuxTheme.shadowOpacity(1))
    }

    function test_applyPaletteAcceptsM3AndLegacy() {
        var saved = {}
        var roles = ["primary", "onPrimary", "surface", "onSurface",
                     "surfaceContainerHigh", "outlineVariant", "error"]
        for (var i = 0; i < roles.length; ++i)
            saved[roles[i]] = String(token(roles[i]))
        DuxTheme.applyPalette({
            "primary": "#123456",
            "surface": "#101112",
            "onSurface": "#eeeeff",
            "accent": "#654321"          // legacy name, must map to primary
        })
        compare(String(DuxTheme.primary), "#654321", "legacy accent maps to primary")
        compare(String(DuxTheme.surface), "#101112")
        compare(String(DuxTheme.m3.onSurface), "#eeeeff")
        // Restore so pixel tests below see the shipped palette.
        var restore = {}
        for (var j = 0; j < roles.length; ++j)
            restore[roles[j]] = saved[roles[j]]
        DuxTheme.applyPalette(restore)
    }

    // --- theme hook -------------------------------------------------------
    function test_themeApplyPaletteAcceptsOnlyColours() {
        var originalBackground = DuxTheme.background
        var originalSurface = DuxTheme.surface
        DuxTheme.applyPalette({
            background: "#102030",
            accent: "#abcdef",
            surface: "not-a-colour",
            bogus: "#ffffff"
        })
        compare(DuxTheme.background, "#102030")
        compare(DuxTheme.accent, "#abcdef")
        compare(DuxTheme.surface, originalSurface, "invalid colours must be ignored")
        // Restore so later pixel tests see the shipped palette again.
        DuxTheme.applyPalette({ background: originalBackground })
        compare(DuxTheme.background, originalBackground)
    }

    function test_mailStoreCarriesThemeFromSnapshot() {
        store._apply({ theme: { background: "#0a0b0c", accent: "#ff8800" } })
        compare(store.theme.background, "#0a0b0c")
        compare(store.theme.accent, "#ff8800")
        // Offline must not keep a stale palette around.
        store._enterOffline("offline for theme test")
        compare(JSON.stringify(store.theme), "{}")
    }

    // --- folders (S5.1) ---------------------------------------------------
    function test_foldersPageListsRolesAndCounts() {
        store.loadDemo()
        var page = makePage("../pages/FoldersPage.qml")
        wait(80)
        compare(page.st.folders.length, 4)
        compare(page.st.folders[0].name, "INBOX")
        compare(page.st.folders[1].role, "drafts")
        compare(page.st.folders[1].roleSource, "name")
        verify(!page.busy, "page starts idle")
        var survey = colourSurvey(page)
        console.log("folders survey: samples=" + survey.total + " distinct=" + survey.distinct)
        verify(survey.total > 500, "expected a full page of samples")
        verify(survey.distinct >= 5, "a rendered folder list paints several colours")
        page.destroy()
    }

    function test_foldersPageDeleteNeedsConfirmation() {
        store.loadDemo()
        var page = makePage("../pages/FoldersPage.qml")
        wait(60)

        var received = ""
        page.commandRequested.connect(function (command) { received = command })

        // A folder that still holds mail: the command carries --yes and the
        // page stays busy until the operator acts.
        page.requestDelete("Sent", 2)
        verify(page.busy, "confirming must put the page in busy state")
        compare(page.pendingName, "Sent")
        compare(page.pendingHasMail, true)
        verify(page.pendingCommand.indexOf("folder-delete") >= 0)
        verify(page.pendingCommand.indexOf("--yes") >= 0,
               "a folder with mail must require --yes: " + page.pendingCommand)

        page.confirmDelete()
        verify(received.length > 0, "confirming must emit the command")
        verify(page.busy, "page stays busy until the change is applied")

        // Cancel clears every trace of the pending action.
        page.cancelDelete()
        verify(!page.busy)
        compare(page.pendingName, "")

        // An empty folder needs no confirmation flag.
        page.requestDelete("Drafts", 0)
        compare(page.pendingHasMail, false)
        verify(page.pendingCommand.indexOf("--yes") < 0,
               "an empty folder must not ask for --yes: " + page.pendingCommand)
        page.cancelDelete()
        page.destroy()
    }

    function test_foldersPageOfflineIsNotBlank() {
        // init() leaves the store offline, so the page must explain itself and
        // must not paint a stale folder list from an earlier test.
        var page = makePage("../pages/FoldersPage.qml")
        wait(60)
        compare(page.st.folders.length, 0, "offline must not keep a stale folder list")
        var survey = colourSurvey(page)
        console.log("folders offline survey: samples=" + survey.total + " distinct=" + survey.distinct)
        verify(survey.distinct >= 4, "offline folder view should still paint text")
        page.destroy()
    }

    // --- no store at all --------------------------------------------------
    function test_pagesRenderWithoutAStore() {
        // A page created with no store must still render its degraded view.
        var component = Qt.createComponent("../pages/InboxPage.qml", Component.PreferSynchronous)
        var page = component.createObject(host.contentItem, {})
        verify(page !== null, "page must instantiate without a store")
        page.width = host.contentItem.width
        page.height = host.contentItem.height
        wait(60)
        var empty = findChild(page, "emptyState")
        verify(empty !== null && empty.visible)
        page.destroy()
    }
}
