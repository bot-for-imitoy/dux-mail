package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// fixtureClient dials the fixture's account directly, for assertions that need
// server-side truth (flags, searches) rather than the daemon's own answers.
func fixtureClient(t *testing.T, f *fixture) *mail.Client {
	t.Helper()
	acc, err := f.Daemon.Resolver().Resolve("")
	if err != nil {
		t.Fatalf("resolve fixture account: %v", err)
	}
	cl, err := mail.Dial(acc)
	if err != nil {
		t.Fatalf("dial fixture account: %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

// draftsCount asks the daemon how many messages the drafts mailbox holds.
func draftsCount(t *testing.T, f *fixture) (uint32, uint32) {
	t.Helper()
	var list ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &list); err != nil {
		t.Fatalf("folders.list: %v", err)
	}
	for _, folder := range list.Folders {
		if folder.SpecialUse == "drafts" || folder.Name == "Drafts" {
			return folder.Messages, folder.Unseen
		}
	}
	t.Fatal("no drafts mailbox in the listing")
	return 0, 0
}

func TestDraftDryRunPreviewsWithoutStoring(t *testing.T) {
	f := newFixture(t, nil)

	var data ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "草稿预览",
		Body:    "第一行\n第二行\n",
		To:      []string{"you@example.test"},
		DryRun:  true,
	}, &data); err != nil {
		t.Fatalf("draft.save dry run: %v", err)
	}
	if !data.DryRun {
		t.Error("dry run should be flagged as such")
	}
	if len(data.Plan) == 0 || !strings.Contains(strings.Join(data.Plan, "\n"), "APPEND") {
		t.Errorf("plan = %v, want an APPEND line", data.Plan)
	}
	if strings.Contains(strings.Join(data.Plan, "\n"), `\Seen`) {
		t.Error("plan mentions \\Seen; a draft must never be marked read")
	}
	lower := strings.ToLower(data.Preview)
	for _, want := range []string{"subject:", "message-id:", "content-type: text/plain", "charset=utf-8"} {
		if !strings.Contains(lower, want) {
			t.Errorf("preview missing %q:\n%s", want, data.Preview)
		}
	}
	if strings.Contains(data.Preview, "Content-Type: multipart") {
		t.Errorf("a draft body must be a single text/plain part:\n%s", data.Preview)
	}
	if !strings.Contains(data.Preview, data.MessageID) {
		t.Errorf("preview does not carry the returned Message-ID %q", data.MessageID)
	}
	if !strings.Contains(data.Preview, "you@example.test") {
		t.Errorf("preview missing the recipient:\n%s", data.Preview)
	}
	if data.MessageID == "" || !strings.HasPrefix(data.MessageID, "<") {
		t.Errorf("message_id = %q, want a bracketed id", data.MessageID)
	}
	if n, _ := draftsCount(t, f); n != 0 {
		t.Errorf("dry run stored %d draft(s)", n)
	}
}

func TestDraftSaveNeedsConfirmation(t *testing.T) {
	f := newFixture(t, nil)

	_, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "no confirmation",
		Body:    "should not be stored",
	}, nil)
	if err == nil {
		t.Fatal("an unconfirmed draft save should be refused")
	}
	if code := callErr(t, err).Code; code != ipc.CodeNotConfirmed {
		t.Errorf("code = %q, want %q", code, ipc.CodeNotConfirmed)
	}
	if n, _ := draftsCount(t, f); n != 0 {
		t.Errorf("refused save stored %d draft(s)", n)
	}
}

func TestDraftSaveStoresExactlyOneUnseenDraft(t *testing.T) {
	f := newFixture(t, nil)
	_, unseenBefore := draftsCount(t, f)

	var data ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject:   "保存的草稿",
		Body:      "正文\n",
		To:        []string{"you@example.test"},
		Confirmed: true,
	}, &data); err != nil {
		t.Fatalf("draft.save: %v", err)
	}
	if data.UID == 0 {
		t.Fatalf("no UID returned: %+v", data)
	}
	if data.Replaced {
		t.Error("the first save replaced nothing")
	}
	if n, unseen := draftsCount(t, f); n != 1 || unseen != unseenBefore+1 {
		t.Errorf("drafts messages=%d unseen=%d, want 1 and %d", n, unseen, unseenBefore+1)
	}

	// Server-side truth: the stored flags are exactly \Draft.
	cl := fixtureClient(t, f)
	msg, err := cl.FetchMessage(data.Mailbox, data.UID)
	if err != nil {
		t.Fatalf("fetch saved draft: %v", err)
	}
	if flags := strings.Join(msg.Flags, " "); flags != `\Draft` {
		t.Errorf("flags = %q, want exactly \\Draft", flags)
	}
	if strings.Contains(strings.Join(msg.Flags, " "), `\Seen`) {
		t.Fatal("saved draft is \\Seen: it would look sent")
	}
	if msg.Subject != "保存的草稿" {
		t.Errorf("stored subject = %q", msg.Subject)
	}
	if !strings.Contains(msg.Text, "正文") {
		t.Errorf("stored body = %q", msg.Text)
	}
}

// TestDraftReplaceByUIDLeavesOneCopy is the idempotency requirement, observed
// through the daemon: save, save again replacing the first, expect one draft.
func TestDraftReplaceByUIDLeavesOneCopy(t *testing.T) {
	f := newFixture(t, nil)

	var first ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "draft v1", Body: "first", Confirmed: true,
	}, &first); err != nil {
		t.Fatalf("first save: %v", err)
	}

	var second ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "draft v2", Body: "second", UID: first.UID,
		MessageID: first.MessageID, Confirmed: true,
	}, &second); err != nil {
		t.Fatalf("second save: %v", err)
	}
	if second.UID == first.UID {
		t.Errorf("second save kept uid %d; a new copy should be appended first", first.UID)
	}
	if !second.Replaced {
		t.Error("second save should report the old copy as removed")
	}
	if n, _ := draftsCount(t, f); n != 1 {
		t.Fatalf("drafts = %d after replacement, want exactly 1", n)
	}

	cl := fixtureClient(t, f)
	if _, err := cl.FetchMessage("Drafts", first.UID); err == nil {
		t.Error("old draft still exists after a successful replacement")
	}
	uids, err := cl.FindByMessageID("Drafts", first.MessageID)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(uids) != 1 || uids[0] != second.UID {
		t.Errorf("copies with this Message-ID = %v, want [%d]", uids, second.UID)
	}
}

// TestDraftReplaceByMessageIDLeavesOneCopy is the same guarantee for a client
// that lost the UID: the stable Message-ID is enough to find the old copy.
func TestDraftReplaceByMessageIDLeavesOneCopy(t *testing.T) {
	f := newFixture(t, nil)

	var first ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "draft v1", Body: "first", Confirmed: true,
	}, &first); err != nil {
		t.Fatalf("first save: %v", err)
	}

	var second ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "draft v2", Body: "second", MessageID: first.MessageID, Confirmed: true,
	}, &second); err != nil {
		t.Fatalf("second save: %v", err)
	}
	if !second.Replaced {
		t.Errorf("second save = %+v, want replaced=true via Message-ID lookup", second)
	}
	if n, _ := draftsCount(t, f); n != 1 {
		t.Fatalf("drafts = %d after Message-ID replacement, want exactly 1", n)
	}
}

// TestDraftSurvivesFailedOldDeletion constructs the failure the ordering rule
// exists for: the new copy is appended, removing the old one fails. The new
// draft must survive and stay discoverable; the extra copy is reported, not
// hidden.
func TestDraftSurvivesFailedOldDeletion(t *testing.T) {
	f := newFixture(t, nil)

	var first ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "draft v1", Body: "first", Confirmed: true,
	}, &first); err != nil {
		t.Fatalf("first save: %v", err)
	}

	// Break EXPUNGE: STORE \Deleted succeeds but the expunge step fails, which
	// is exactly a half-completed removal.
	f.Mail.FailExpunge(true)

	var second ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "draft v2", Body: "second", UID: first.UID,
		MessageID: first.MessageID, Confirmed: true,
	}, &second); err != nil {
		t.Fatalf("save must still succeed when only the cleanup fails: %v", err)
	}
	if second.Replaced {
		t.Error("replaced should be false when the old copy could not be removed")
	}
	if second.Warning == "" {
		t.Fatal("a failed cleanup must be reported in warning")
	}
	if !strings.Contains(second.Warning, "extra copy remains") {
		t.Errorf("warning = %q, should say the extra copy remains", second.Warning)
	}
	if second.UID == 0 {
		t.Fatal("no UID reported for the new draft")
	}

	// The new draft must still exist on the server and be findable.
	cl := fixtureClient(t, f)
	if _, err := cl.FetchMessage("Drafts", second.UID); err != nil {
		t.Fatalf("new draft missing after failed cleanup: %v", err)
	}
	if msg, err := cl.FetchMessage("Drafts", second.UID); err == nil && !strings.Contains(msg.Text, "second") {
		t.Errorf("new draft body = %q, want the second revision", msg.Text)
	}
	uids, err := cl.FindByMessageID("Drafts", first.MessageID)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	found := false
	for _, uid := range uids {
		if uid == second.UID {
			found = true
		}
	}
	if !found {
		t.Errorf("new draft uid %d not among copies %v", second.UID, uids)
	}
	if len(uids) < 2 {
		t.Errorf("expected the leftover old copy to remain visible, got %v", uids)
	}
}

// TestDraftSavedEventIsOptIn checks the event contract: emitted for a client
// that subscribed, invisible to one that did not.
func TestDraftSavedEventIsOptIn(t *testing.T) {
	f := newFixture(t, nil)

	events, _, err := f.Client.CallWithEvents(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "event draft", Body: "hello", Confirmed: true,
	}, []string{ipc.EventDraftSaved})
	if err != nil {
		t.Fatalf("draft.save with events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one draft.saved", events)
	}
	if events[0].Event != ipc.EventDraftSaved {
		t.Errorf("event = %q, want %q", events[0].Event, ipc.EventDraftSaved)
	}
	var payload ipc.DraftSavedData
	if err := json.Unmarshal(events[0].Data, &payload); err != nil {
		t.Fatalf("decode event data: %v", err)
	}
	if payload.Mailbox != "Drafts" || payload.UID == 0 || payload.MessageID == "" {
		t.Errorf("event payload = %+v", payload)
	}

	// No subscription, no events.
	var plain ipc.DraftSaveData
	events2, _, err := f.Client.CallWithEvents(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "no subscription", Body: "hello", Confirmed: true,
	}, nil)
	if err != nil {
		t.Fatalf("draft.save without events: %v", err)
	}
	if len(events2) != 0 {
		t.Errorf("unsubscribed call received %+v", events2)
	}
	_ = plain
}

// TestDraftLocalRecordFailureIsReconcilable covers the "APPEND worked but the
// local write failed" case: the response must say so, the draft must still be
// on the server, and the next save must repair the pointer by Message-ID.
func TestDraftLocalRecordFailureIsReconcilable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based failure injection does not apply to root")
	}
	f := newFixture(t, nil)

	cfgDir := filepath.Join(f.Dir, "dux-mail")
	if err := os.Chmod(cfgDir, 0o500); err != nil {
		t.Fatalf("chmod config dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0o700) })

	var first ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "local write fails", Body: "still stored", Confirmed: true,
	}, &first); err != nil {
		t.Fatalf("save should succeed even when the local record cannot be written: %v", err)
	}
	if !first.Reconcile {
		t.Errorf("reconcile = false, want true after a failed local write: %+v", first)
	}
	if first.Warning == "" {
		t.Error("a failed local write must be reported in warning")
	}
	if first.UID == 0 {
		t.Fatal("no uid for the stored draft")
	}

	// The draft really is on the server.
	cl := fixtureClient(t, f)
	if _, err := cl.FetchMessage(first.Mailbox, first.UID); err != nil {
		t.Fatalf("draft missing despite a successful APPEND: %v", err)
	}

	// Once the directory is writable again, saving with the same Message-ID
	// finds the draft by header and leaves exactly one copy.
	if err := os.Chmod(cfgDir, 0o700); err != nil {
		t.Fatalf("restore config dir: %v", err)
	}
	var second ipc.DraftSaveData
	if _, err := f.Client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "local write fails v2", Body: "second", MessageID: first.MessageID, Confirmed: true,
	}, &second); err != nil {
		t.Fatalf("reconciling save: %v", err)
	}
	if n, _ := draftsCount(t, f); n != 1 {
		t.Fatalf("drafts = %d after reconciliation, want 1", n)
	}
}
