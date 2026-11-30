package mail

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestRoleFromAttrs(t *testing.T) {
	cases := []struct {
		attrs []imap.MailboxAttr
		want  string
	}{
		{nil, ""},
		{[]imap.MailboxAttr{imap.MailboxAttrDrafts}, "drafts"},
		{[]imap.MailboxAttr{imap.MailboxAttrSent}, "sent"},
		{[]imap.MailboxAttr{imap.MailboxAttrTrash}, "trash"},
		{[]imap.MailboxAttr{imap.MailboxAttrJunk}, "junk"},
		{[]imap.MailboxAttr{imap.MailboxAttrArchive}, "archive"},
		{[]imap.MailboxAttr{imap.MailboxAttrAll}, "all"},
		// SERVER's RFC 6154 role wins over a misleading name.
		{[]imap.MailboxAttr{imap.MailboxAttrHasNoChildren, imap.MailboxAttrDrafts}, "drafts"},
	}
	for _, c := range cases {
		if got := RoleFromAttrs(c.attrs); got != c.want {
			t.Errorf("RoleFromAttrs(%v) = %q, want %q", c.attrs, got, c.want)
		}
	}
}

func TestRoleFromName(t *testing.T) {
	cases := map[string]string{
		"INBOX":            "",
		"Drafts":           "drafts",
		"drafts":           "drafts",
		"  Drafts  ":       "drafts",
		"草稿箱":              "drafts",
		"草稿":               "drafts",
		"INBOX/Drafts":     "drafts",
		"Personal/Drafts":  "drafts",
		"Sent":             "sent",
		"Sent Items":       "sent",
		"已发送邮件":            "sent",
		"Trash":            "trash",
		"Deleted Items":    "trash",
		"废纸篓":              "trash",
		"Junk":             "junk",
		"垃圾邮件":             "junk",
		"Archive":          "archive",
		"归档":               "archive",
		"Notes":            "",
		"Important":        "",
		"Some Sent Things": "", // substring matches must not count
	}
	for name, want := range cases {
		if got := RoleFromName(name); got != want {
			t.Errorf("RoleFromName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestIsINBOX(t *testing.T) {
	for _, name := range []string{"INBOX", "inbox", "Inbox", " INBOX "} {
		if !IsINBOX(name) {
			t.Errorf("IsINBOX(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"INBOX/Drafts", "Drafts", "", "INBOX2"} {
		if IsINBOX(name) {
			t.Errorf("IsINBOX(%q) = true, want false", name)
		}
	}
}

// TestFoldersAgainstFakeServer exercises the capability-gated LIST + STATUS
// path: the fake server advertises neither SPECIAL-USE nor LIST-STATUS, so
// this is exactly the "no RFC 6154" fallback that real providers still hit.
func TestFoldersAgainstFakeServer(t *testing.T) {
	cl, _ := newTestClient(t)

	folders, err := cl.Folders()
	if err != nil {
		t.Fatalf("folders: %v", err)
	}
	if len(folders) != 4 {
		t.Fatalf("listed %d folders, want 4: %+v", len(folders), folders)
	}
	if folders[0].Name != "INBOX" {
		t.Errorf("first folder = %q, want INBOX first", folders[0].Name)
	}

	byName := map[string]Folder{}
	for _, f := range folders {
		byName[f.Name] = f
		if f.UIDValidity == 0 {
			t.Errorf("folder %q has no UIDVALIDITY", f.Name)
		}
	}
	if got := byName["Drafts"].SpecialUse; got != "drafts" {
		t.Errorf("Drafts role = %q, want drafts (name fallback)", got)
	}
	if got := byName["Drafts"].SpecialUseSource; got != "name" {
		t.Errorf("Drafts role source = %q, want name", got)
	}
	if got := byName["INBOX"].SpecialUse; got != "" {
		t.Errorf("INBOX role = %q, want empty", got)
	}
	if got := byName["INBOX"].Messages; got != 4 {
		t.Errorf("INBOX messages = %d, want 4", got)
	}
}

// TestFolderMutationAgainstFakeServer covers CREATE/RENAME/DELETE and the
// UIDVALIDITY observation the daemon relies on: after a rename the new name
// reports its own UIDVALIDITY, which is why a rename must invalidate caches
// instead of assuming UIDs survived.
func TestFolderMutationAgainstFakeServer(t *testing.T) {
	cl, _ := newTestClient(t)

	if err := cl.CreateMailbox("Projects"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if st, err := cl.MailboxStatus("Projects"); err != nil {
		t.Fatalf("status after create: %v", err)
	} else if st.UIDValidity == 0 {
		t.Error("created mailbox has no UIDVALIDITY")
	}

	if err := cl.RenameMailbox("Projects", "Projects 2026"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := cl.MailboxStatus("Projects"); err == nil {
		t.Error("old name still exists after rename")
	}
	after, err := cl.MailboxStatus("Projects 2026")
	if err != nil {
		t.Fatalf("status after rename: %v", err)
	}
	if after.UIDValidity == 0 {
		t.Error("renamed mailbox has no UIDVALIDITY")
	}

	if err := cl.DeleteMailbox("Projects 2026"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := cl.MailboxStatus("Projects 2026"); err == nil {
		t.Error("mailbox still exists after delete")
	}
}
