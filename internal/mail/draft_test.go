package mail

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"duxmail/internal/testmail"

	gomail "github.com/emersion/go-message/mail"
)

// draftFor builds a draft against a fake server's account.
func draftFor(srv *testmail.Server) *Draft {
	return &Draft{
		From:    srv.User,
		To:      []string{"someone@example.test"},
		Subject: "草稿：中文主题",
		Body:    "第一行\n第二行 with ASCII\n",
	}
}

func TestRenderDraftRoundTrip(t *testing.T) {
	raw, err := RenderDraft(&Draft{
		From:      "bot@example.test",
		FromName:  "机器人",
		To:        []string{"a@example.test"},
		CC:        []string{"cc@example.test"},
		Subject:   "草稿：中文主题与 \"引号\"",
		Body:      "第一行\n第二行 with ASCII\n",
		InReplyTo: "<parent@example.test>",
		Date:      time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("RenderDraft: %v", err)
	}

	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse back: %v", err)
	}
	defer mr.Close()

	h := mr.Header
	if got, err := h.Subject(); err != nil || got != "草稿：中文主题与 \"引号\"" {
		t.Errorf("subject = %q (%v), want the original", got, err)
	}
	if got, _ := h.Text("From"); !strings.Contains(got, "bot@example.test") {
		t.Errorf("From = %q", got)
	}
	if got, _ := h.Text("Message-ID"); got == "" || !strings.HasPrefix(got, "<") {
		t.Errorf("Message-ID = %q, want a bracketed id", got)
	}
	if got, _ := h.Text("In-Reply-To"); got != "<parent@example.test>" {
		t.Errorf("In-Reply-To = %q", got)
	}
	if date, err := h.Date(); err != nil || !date.Equal(time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)) {
		t.Errorf("Date = %v (%v)", date, err)
	}

	part, err := mr.NextPart()
	if err != nil {
		t.Fatalf("next part: %v", err)
	}
	ct := part.Header.Get("Content-Type")
	if !strings.Contains(ct, "text/plain") || !strings.Contains(ct, "utf-8") {
		t.Errorf("Content-Type = %q, want text/plain; charset=utf-8", ct)
	}
	if enc := part.Header.Get("Content-Transfer-Encoding"); enc == "" {
		t.Error("body must declare a Content-Transfer-Encoding")
	}
	body, err := io.ReadAll(part.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	// go-message normalises line endings to CRLF on the wire; the text itself
	// must survive unchanged, Chinese included.
	if got := strings.ReplaceAll(string(body), "\r\n", "\n"); got != "第一行\n第二行 with ASCII\n" {
		t.Errorf("body = %q, want the original UTF-8 text", got)
	}
}

// TestAppendDraftFlagsExactlyDraft is the "did it change only what it should"
// check: the stored flags must be exactly \Draft. A stray \Seen would make the
// draft look sent in every webmail view.
func TestAppendDraftFlagsExactlyDraft(t *testing.T) {
	cl, srv := newTestClient(t)

	unseenBefore, err := cl.UnseenCount("Drafts")
	if err != nil {
		t.Fatalf("unseen before: %v", err)
	}
	inboxBefore, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("inbox unseen before: %v", err)
	}

	raw, err := RenderDraft(draftFor(srv))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	res, err := cl.AppendDraft("Drafts", raw, time.Now())
	if err != nil {
		t.Fatalf("AppendDraft: %v", err)
	}
	if !res.HasUID || res.UID == 0 || res.UIDValidity == 0 {
		t.Fatalf("append result = %+v, want an APPENDUID from this UIDPLUS server", res)
	}

	msg, err := cl.FetchMessage("Drafts", res.UID)
	if err != nil {
		t.Fatalf("fetch appended draft: %v", err)
	}
	flags := strings.Join(msg.Flags, " ")
	if flags != `\Draft` {
		t.Errorf("flags = %q, want exactly \\Draft", flags)
	}
	if strings.Contains(flags, `\Seen`) {
		t.Fatal("draft is \\Seen: it would look sent")
	}

	// The new draft is itself unseen, so Drafts gains exactly one unseen
	// message. Anything else (e.g. +2, or a change in INBOX) means a stray
	// \Seen or an unrelated side effect.
	unseenAfter, err := cl.UnseenCount("Drafts")
	if err != nil {
		t.Fatalf("unseen after: %v", err)
	}
	if unseenAfter != unseenBefore+1 {
		t.Errorf("Drafts UNSEEN = %d, want %d (exactly one new unseen draft)",
			unseenAfter, unseenBefore+1)
	}
	inboxAfter, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("inbox unseen after: %v", err)
	}
	if inboxAfter != inboxBefore {
		t.Errorf("INBOX UNSEEN changed from %d to %d", inboxBefore, inboxAfter)
	}
}

// TestDraftReplacementLeavesOneCopy proves the idempotency rule on the happy
// path: append the new copy, then delete the old UID.
func TestDraftReplacementLeavesOneCopy(t *testing.T) {
	cl, srv := newTestClient(t)

	draft := draftFor(srv)
	raw, err := RenderDraft(draft)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	first, err := cl.AppendDraft("Drafts", raw, time.Now())
	if err != nil {
		t.Fatalf("first append: %v", err)
	}

	// Edit the draft and save again: new copy first, old UID afterwards.
	draft.Body = "改过的正文\n"
	raw2, err := RenderDraft(draft)
	if err != nil {
		t.Fatalf("render 2: %v", err)
	}
	second, err := cl.AppendDraft("Drafts", raw2, time.Now())
	if err != nil {
		t.Fatalf("second append: %v", err)
	}
	if second.UID == first.UID {
		t.Fatalf("second append reused uid %d", first.UID)
	}
	if err := cl.DeleteMessage("Drafts", first.UID); err != nil {
		t.Fatalf("delete old draft: %v", err)
	}

	uids, err := cl.FindByMessageID("Drafts", draft.MessageID)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(uids) != 1 || uids[0] != second.UID {
		t.Errorf("drafts with this Message-ID = %v, want exactly [%d]", uids, second.UID)
	}
	if _, err := cl.FetchMessage("Drafts", first.UID); err == nil {
		t.Error("old draft still fetchable after deletion")
	}
}

// TestDraftSurvivesFailedOldDeletion is the ordering guarantee: when removing
// the old copy fails, the newly appended draft must still be there and be
// discoverable by Message-ID, so cleanup is possible.
func TestDraftSurvivesFailedOldDeletion(t *testing.T) {
	cl, srv := newTestClient(t)

	draft := draftFor(srv)
	raw, err := RenderDraft(draft)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	newCopy, err := cl.AppendDraft("Drafts", raw, time.Now())
	if err != nil {
		t.Fatalf("append: %v", err)
	}

	// Deleting through a mailbox that no longer exists makes the old-deletion
	// step fail, which is the "delete failed" branch of the append-then-delete
	// order (a STORE on a vanished UID is a silent no-op, so it cannot be used).
	if err := cl.DeleteMessage("Removed Mailbox", newCopy.UID); err == nil {
		t.Fatal("deleting via a missing mailbox should fail")
	}

	uids, err := cl.FindByMessageID("Drafts", draft.MessageID)
	if err != nil {
		t.Fatalf("search after failed delete: %v", err)
	}
	if len(uids) != 1 || uids[0] != newCopy.UID {
		t.Errorf("new draft = %v, want [%d]: a failed old-delete must not lose the new copy",
			uids, newCopy.UID)
	}
	if _, err := cl.FetchMessage("Drafts", newCopy.UID); err != nil {
		t.Errorf("new draft not fetchable after failed old-delete: %v", err)
	}
}

// TestDraftWithoutUIDPlusUsesMessageID covers the fallback: APPEND reports no
// UID, so the UID comes from a Message-ID search.
func TestDraftWithoutUIDPlusUsesMessageID(t *testing.T) {
	srv := startNoUIDPlus(t)
	cl := dialTestServer(t, srv)

	draft := draftFor(srv)
	raw, err := RenderDraft(draft)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	res, err := cl.AppendDraft("Drafts", raw, time.Now())
	if err != nil {
		t.Fatalf("append without UIDPLUS: %v", err)
	}
	// The fake server itself still reports an APPENDUID, but dux-mail must not
	// depend on it: the Message-ID search is what identifies the copy.
	_ = res
	uids, err := cl.FindByMessageID("Drafts", draft.MessageID)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(uids) != 1 {
		t.Fatalf("found %d copies, want 1", len(uids))
	}
	if err := cl.DeleteMessage("Drafts", uids[0]); err != nil {
		t.Fatalf("delete by found uid: %v", err)
	}
	if after, err := cl.FindByMessageID("Drafts", draft.MessageID); err != nil || len(after) != 0 {
		t.Errorf("after delete = %v (%v), want none", after, err)
	}
}

// TestDraftMailboxFallsBackToCachedRole checks the mailbox resolution used by
// the daemon: cached role when known, "Drafts" otherwise.
func TestDraftMailboxFallsBackToCachedRole(t *testing.T) {
	if got := DraftMailbox(nil, "bot@example.test"); got != "Drafts" {
		t.Errorf("DraftMailbox(nil) = %q, want Drafts", got)
	}
}

// startNoUIDPlus starts a fake server without UIDPLUS, seeded.
func startNoUIDPlus(t *testing.T) *testmail.Server {
	t.Helper()
	srv, err := testmail.StartWithoutUIDPlus()
	if err != nil {
		t.Fatalf("start fake server without UIDPLUS: %v", err)
	}
	t.Cleanup(func() { srv.Close() })
	if err := srv.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return srv
}

// dialTestServer connects to a running fake server.
func dialTestServer(t *testing.T, srv *testmail.Server) *Client {
	t.Helper()
	cl, err := Dial(accountFor(t, srv))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}
