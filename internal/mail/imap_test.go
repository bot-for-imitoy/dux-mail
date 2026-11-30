package mail

import (
	"net"
	"strings"
	"testing"

	"duxmail/internal/config"
	"duxmail/internal/testmail"
)

// accountFor builds an Account pointing at a fake server.
func accountFor(t *testing.T, srv *testmail.Server) *config.Account {
	t.Helper()
	host, port, err := net.SplitHostPort(srv.Addr)
	if err != nil {
		t.Fatalf("split addr %q: %v", srv.Addr, err)
	}
	sec := config.SecurityNone
	if srv.Secure {
		sec = config.SecurityTLS
		t.Setenv("DUXMAIL_TLS_INSECURE", "1")
	}
	return &config.Account{
		Name:         srv.User,
		Email:        srv.User,
		Password:     srv.Pass,
		IMAPHost:     host,
		IMAPPort:     mustAtoi(t, port),
		IMAPSecurity: sec,
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			t.Fatalf("port %q is not numeric", s)
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// newTestClient starts a seeded fake server and returns a connected client.
func newTestClient(t *testing.T) (*Client, *testmail.Server) {
	t.Helper()
	srv, err := testmail.Start()
	if err != nil {
		t.Fatalf("start fake server: %v", err)
	}
	t.Cleanup(func() { srv.Close() })
	if err := srv.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cl, err := Dial(accountFor(t, srv))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl, srv
}

func TestLoginSelectFetchSummary(t *testing.T) {
	cl, _ := newTestClient(t)

	res, err := cl.List(ListOptions{Limit: 5})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Total != 4 {
		t.Errorf("total = %d, want 4", res.Total)
	}
	if len(res.Messages) != 4 {
		t.Fatalf("listed %d messages, want 4", len(res.Messages))
	}

	// Newest first: the 11:05 HTML message must come before the oldest one.
	if res.Messages[0].Subject != "HTML only message" {
		t.Errorf("first subject = %q, want %q", res.Messages[0].Subject, "HTML only message")
	}
	last := res.Messages[len(res.Messages)-1]
	if last.Subject != "最旧的一封" {
		t.Errorf("last subject = %q, want %q", last.Subject, "最旧的一封")
	}

	// UTF-8 header decoding through the IMAP envelope decoder.
	var sawAttachment bool
	for _, m := range res.Messages {
		if m.Subject == "带附件的邮件" {
			sawAttachment = true
			if m.FromName != "李四" {
				t.Errorf("from name = %q, want 李四", m.FromName)
			}
			if m.FromAddr != "lisi@example.test" {
				t.Errorf("from addr = %q", m.FromAddr)
			}
			if !m.HasAttachments {
				t.Errorf("message %q should report an attachment", m.Subject)
			}
			if m.Size <= 0 {
				t.Errorf("size not populated for %q", m.Subject)
			}
			if m.UID == 0 {
				t.Errorf("uid not populated for %q", m.Subject)
			}
		}
	}
	if !sawAttachment {
		t.Fatal("seeded attachment message missing from listing")
	}
}

func TestLimitIsRespected(t *testing.T) {
	cl, _ := newTestClient(t)

	res, err := cl.List(ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Messages) != 2 {
		t.Errorf("listed %d messages with --limit 2, want 2", len(res.Messages))
	}
	if res.Total != 4 {
		t.Errorf("total = %d, want 4 (total must ignore the limit)", res.Total)
	}
	// The two newest, newest first.
	want := []string{"HTML only message", "带附件的邮件"}
	for i, w := range want {
		if res.Messages[i].Subject != w {
			t.Errorf("messages[%d] = %q, want %q", i, res.Messages[i].Subject, w)
		}
	}
}

func TestFetchBodyAndAttachments(t *testing.T) {
	cl, _ := newTestClient(t)

	list, err := cl.List(ListOptions{Limit: 5})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	bySubject := map[string]uint32{}
	for _, m := range list.Messages {
		bySubject[m.Subject] = m.UID
	}

	// Plain text body.
	msg, err := cl.FetchMessage("INBOX", bySubject["测试邮件一"])
	if err != nil {
		t.Fatalf("fetch plain: %v", err)
	}
	if !strings.Contains(msg.Text, "第一封测试邮件的正文") {
		t.Errorf("plain body = %q", msg.Text)
	}
	if msg.MessageID != "<sample-1@example.test>" {
		t.Errorf("message id = %q", msg.MessageID)
	}

	// Attachment metadata plus the text part beside it.
	msg, err = cl.FetchMessage("INBOX", bySubject["带附件的邮件"])
	if err != nil {
		t.Fatalf("fetch attachment: %v", err)
	}
	if !strings.Contains(msg.Text, "请查收报表") {
		t.Errorf("attachment message body = %q", msg.Text)
	}
	if len(msg.Attach) != 1 {
		t.Fatalf("attachments = %+v, want 1", msg.Attach)
	}
	att := msg.Attach[0]
	if att.Filename != "report.pdf" || att.ContentType != "application/pdf" {
		t.Errorf("attachment = %+v", att)
	}
	if att.Inline {
		t.Errorf("attachment should not be inline")
	}

	// HTML-only message falls back to text.
	msg, err = cl.FetchMessage("INBOX", bySubject["HTML only message"])
	if err != nil {
		t.Fatalf("fetch html: %v", err)
	}
	if msg.HTML == "" {
		t.Error("html body not captured")
	}
	if !strings.Contains(msg.Text, "Hello HTML world.") {
		t.Errorf("html->text fallback = %q", msg.Text)
	}
}

// TestUnseenCountReflectsStore checks the STATUS-based counter used to prove
// that fetching a message has no side effects.
func TestUnseenCountReflectsStore(t *testing.T) {
	cl, _ := newTestClient(t)

	before, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("unseen count: %v", err)
	}
	if before == 0 {
		t.Fatal("fixture should start with unread messages")
	}

	list, err := cl.List(ListOptions{Limit: 1})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	uid := list.Messages[0].UID

	if err := cl.SetSeen("INBOX", uid, true); err != nil {
		t.Fatalf("set seen: %v", err)
	}
	after, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("unseen count: %v", err)
	}
	if after != before-1 {
		t.Errorf("unseen = %d, want %d", after, before-1)
	}

	// Clearing the flag must bring the count back.
	if err := cl.SetSeen("INBOX", uid, false); err != nil {
		t.Fatalf("clear seen: %v", err)
	}
	restored, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("unseen count: %v", err)
	}
	if restored != before {
		t.Errorf("unseen = %d, want %d after clearing", restored, before)
	}
}

// TestFetchKeepsUnseenCountStable is the exact acceptance check run against
// the real account: the unseen count must be identical before and after a
// body fetch.
func TestFetchKeepsUnseenCountStable(t *testing.T) {
	cl, _ := newTestClient(t)

	before, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("unseen count: %v", err)
	}
	list, err := cl.List(ListOptions{Limit: 4})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, m := range list.Messages {
		if _, err := cl.FetchMessage("INBOX", m.UID); err != nil {
			t.Fatalf("fetch uid %d: %v", m.UID, err)
		}
	}
	after, err := cl.UnseenCount("INBOX")
	if err != nil {
		t.Fatalf("unseen count: %v", err)
	}
	if before != after {
		t.Errorf("unseen count changed by a read: %d -> %d", before, after)
	}
}

func TestFetchDoesNotMarkSeen(t *testing.T) {
	cl, _ := newTestClient(t)

	list, err := cl.List(ListOptions{Limit: 5})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	uid := list.Messages[0].UID
	if _, err := cl.FetchMessage("INBOX", uid); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	after, err := cl.List(ListOptions{Limit: 5})
	if err != nil {
		t.Fatalf("relist: %v", err)
	}
	for _, m := range after.Messages {
		if m.UID == uid && m.Seen {
			t.Fatal("BODY.PEEK fetch must not set \\Seen")
		}
	}
}

func TestUnseenFilter(t *testing.T) {
	cl, _ := newTestClient(t)

	all, err := cl.List(ListOptions{Limit: 5})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if err := cl.MarkSeen("INBOX", all.Messages[0].UID); err != nil {
		t.Fatalf("mark seen: %v", err)
	}
	unseen, err := cl.List(ListOptions{Limit: 5, Unseen: true})
	if err != nil {
		t.Fatalf("list unseen: %v", err)
	}
	if len(unseen.Messages) != len(all.Messages)-1 {
		t.Errorf("unseen = %d, want %d", len(unseen.Messages), len(all.Messages)-1)
	}
	for _, m := range unseen.Messages {
		if m.Seen {
			t.Errorf("unseen listing returned a seen message: %q", m.Subject)
		}
	}
}

func TestMailboxes(t *testing.T) {
	cl, _ := newTestClient(t)

	names, err := cl.Mailboxes()
	if err != nil {
		t.Fatalf("mailboxes: %v", err)
	}
	want := map[string]bool{"INBOX": false, "Sent": false, "Drafts": false, "Trash": false}
	for _, n := range names {
		if _, ok := want[n]; ok {
			want[n] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("mailbox %q missing from %v", name, names)
		}
	}
}

func TestTLSFakeServer(t *testing.T) {
	srv, err := testmail.StartTLS()
	if err != nil {
		t.Fatalf("start tls server: %v", err)
	}
	t.Cleanup(func() { srv.Close() })
	if err := srv.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cl, err := Dial(accountFor(t, srv))
	if err != nil {
		t.Fatalf("dial over TLS: %v", err)
	}
	defer cl.Close()

	res, err := cl.List(ListOptions{Limit: 3})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Messages) != 3 {
		t.Errorf("listed %d, want 3", len(res.Messages))
	}
}

func TestBadPasswordDoesNotLeak(t *testing.T) {
	srv, err := testmail.Start()
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { srv.Close() })

	acc := accountFor(t, srv)
	wrong := "definitely-wrong-password"
	acc.Password = wrong

	_, err = Dial(acc)
	if err == nil {
		t.Fatal("expected login failure")
	}
	if strings.Contains(err.Error(), wrong) {
		t.Fatalf("error leaks the password: %v", err)
	}
	if !strings.Contains(err.Error(), "login") {
		t.Errorf("error should mention login: %v", err)
	}
}

func TestFetchUnknownUID(t *testing.T) {
	cl, _ := newTestClient(t)
	if _, err := cl.FetchMessage("INBOX", 999999); err == nil {
		t.Fatal("expected an error for a non-existent UID")
	}
}
