package mail

import (
	"fmt"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// Folder is one mailbox with the metadata dux-mail needs to present it.
type Folder struct {
	Name       string   `json:"name"`
	Delimiter  string   `json:"delimiter,omitempty"`
	Attributes []string `json:"attributes,omitempty"`
	// SpecialUse is the RFC 6154 role: drafts, sent, trash, junk, archive,
	// all, or "".
	SpecialUse string `json:"special_use,omitempty"`
	// SpecialUseSource records where the role came from: "server" for an RFC
	// 6154 attribute, "name" for the localised-name fallback, "" for none.
	SpecialUseSource string `json:"special_use_source,omitempty"`
	UIDValidity      uint32 `json:"uid_validity,omitempty"`
	Messages         uint32 `json:"messages"`
	Unseen           uint32 `json:"unseen"`
}

// MailboxStatus is the subset of STATUS dux-mail caches.
type MailboxStatus struct {
	UIDValidity uint32
	Messages    uint32
	Unseen      uint32
}

// Folders lists every mailbox (LIST "" "*") with special-use roles and the
// UIDVALIDITY/MESSAGES/UNSEEN triple.
//
// RFC 6154 roles are requested only when the server advertises SPECIAL-USE,
// and LIST-STATUS only when it advertises LIST-STATUS; otherwise each mailbox
// costs one STATUS round-trip. A mailbox whose STATUS fails keeps the LIST
// data instead of failing the whole call: one broken folder should not hide
// the other twenty.
func (cl *Client) Folders() ([]Folder, error) {
	caps := cl.c.Caps()

	opts := &imap.ListOptions{}
	if caps.Has(imap.CapSpecialUse) {
		opts.ReturnSpecialUse = true
	}
	listStatus := caps.Has(imap.CapListStatus)
	if listStatus {
		opts.ReturnStatus = &imap.StatusOptions{
			NumMessages: true,
			UIDValidity: true,
			NumUnseen:   true,
		}
	}

	data, err := cl.c.List("", "*", opts).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap list mailboxes: %w", maskErr(err, cl.account.Password))
	}

	out := make([]Folder, 0, len(data))
	for _, l := range data {
		f := Folder{
			Name:       l.Mailbox,
			Delimiter:  delimiterString(l.Delim),
			Attributes: attrStrings(l.Attrs),
		}
		f.SpecialUse, f.SpecialUseSource = roleFor(f.Name, l.Attrs)

		if l.Status != nil {
			f.UIDValidity = l.Status.UIDValidity
			if l.Status.NumMessages != nil {
				f.Messages = *l.Status.NumMessages
			}
			if l.Status.NumUnseen != nil {
				f.Unseen = *l.Status.NumUnseen
			}
		} else if !listStatus {
			if st, err := cl.MailboxStatus(f.Name); err == nil {
				f.UIDValidity = st.UIDValidity
				f.Messages = st.Messages
				f.Unseen = st.Unseen
			}
		}
		out = append(out, f)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name == "INBOX" {
			return out[j].Name != "INBOX"
		}
		if out[j].Name == "INBOX" {
			return false
		}
		return strings.ToUpper(out[i].Name) < strings.ToUpper(out[j].Name)
	})
	return out, nil
}

// MailboxStatus runs STATUS uidvalidity/messages/unseen for one mailbox.
func (cl *Client) MailboxStatus(mailbox string) (MailboxStatus, error) {
	data, err := cl.c.Status(mailbox, &imap.StatusOptions{
		NumMessages: true,
		UIDValidity: true,
		NumUnseen:   true,
	}).Wait()
	if err != nil {
		return MailboxStatus{}, fmt.Errorf("imap status %q: %w", mailbox, maskErr(err, cl.account.Password))
	}
	st := MailboxStatus{UIDValidity: data.UIDValidity}
	if data.NumMessages != nil {
		st.Messages = *data.NumMessages
	}
	if data.NumUnseen != nil {
		st.Unseen = *data.NumUnseen
	}
	return st, nil
}

// CreateMailbox creates a mailbox.
func (cl *Client) CreateMailbox(name string) error {
	if err := cl.c.Create(name, nil).Wait(); err != nil {
		return fmt.Errorf("imap create %q: %w", name, maskErr(err, cl.account.Password))
	}
	return nil
}

// RenameMailbox renames a mailbox.
//
// IMAP RENAME is not atomic: the server may or may not preserve UIDVALIDITY
// and message UIDs, and a half-completed rename can leave the source name
// gone. Callers must re-list afterwards; see FolderRenameOutcome in the daemon.
func (cl *Client) RenameMailbox(oldName, newName string) error {
	if err := cl.c.Rename(oldName, newName, nil).Wait(); err != nil {
		return fmt.Errorf("imap rename %q -> %q: %w", oldName, newName, maskErr(err, cl.account.Password))
	}
	return nil
}

// DeleteMailbox deletes a mailbox.
func (cl *Client) DeleteMailbox(name string) error {
	if err := cl.c.Delete(name).Wait(); err != nil {
		return fmt.Errorf("imap delete %q: %w", name, maskErr(err, cl.account.Password))
	}
	return nil
}

// IsINBOX reports whether name is INBOX under RFC 3501's case-insensitive
// rule. INBOX may not be renamed or deleted: its UIDs are special and remote
// clients assume it exists.
func IsINBOX(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "INBOX")
}

// roleFor resolves a mailbox's special-use role, preferring the server's RFC
// 6154 attribute and falling back to a localised name match.
func roleFor(name string, attrs []imap.MailboxAttr) (role, source string) {
	if role = RoleFromAttrs(attrs); role != "" {
		return role, "server"
	}
	if role = RoleFromName(name); role != "" {
		return role, "name"
	}
	return "", ""
}

// RoleFromAttrs maps RFC 6154 attributes to a role.
func RoleFromAttrs(attrs []imap.MailboxAttr) string {
	for _, a := range attrs {
		switch a {
		case imap.MailboxAttrDrafts:
			return "drafts"
		case imap.MailboxAttrSent:
			return "sent"
		case imap.MailboxAttrTrash:
			return "trash"
		case imap.MailboxAttrJunk:
			return "junk"
		case imap.MailboxAttrArchive:
			return "archive"
		case imap.MailboxAttrAll:
			return "all"
		}
	}
	return ""
}

// roleNames holds the localised fallback names for each role.
//
// Providers that do not implement RFC 6154 still use recognisable names; these
// cover the common English and Chinese spellings, plus the German, French and
// Spanish ones seen on hosted mail. Matching is case-insensitive and ignores
// the parent path, so "INBOX/Drafts" and "Personal Folders/Trash" work too.
var roleNames = map[string][]string{
	"drafts":  {"drafts", "draft", "草稿", "草稿箱", "草稿本", "entwürfe", "brouillons", "borradores"},
	"sent":    {"sent", "sent items", "sent messages", "sent mail", "outbox", "已发送", "已发送邮件", "发件箱", "gesendet", "éléments envoyés", "enviados"},
	"trash":   {"trash", "deleted", "deleted items", "deleted messages", "bin", "已删除", "已删除邮件", "废纸篓", "垃圾桶", "papierkorb", "corbeille", "papelera"},
	"junk":    {"junk", "spam", "junk e-mail", "junk email", "垃圾邮件", "广告邮件", "垃圾箱", "unerwünscht", "courrier indésirable", "correo no deseado"},
	"archive": {"archive", "archives", "归档", "存档", "archiv"},
}

// RoleFromName resolves a role from a localised mailbox name, or "".
func RoleFromName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return ""
	}
	leaf := n
	if i := strings.LastIndexAny(n, "/\\."); i >= 0 && i+1 < len(n) {
		leaf = n[i+1:]
	}
	for role, names := range roleNames {
		for _, candidate := range names {
			if n == candidate || leaf == candidate {
				return role
			}
		}
	}
	return ""
}

// RoleNames picks the best mailbox name for each special-use role.
//
// Preference is server truth, then a config override, then the localised-name
// fallback, so a provider that starts advertising RFC 6154 roles is picked up
// without anyone editing configuration.
func RoleNames(folders []Folder) map[string]string {
	rank := map[string]int{"": 0, "name": 1, "config": 2, "server": 3}
	best := map[string]Folder{}
	for _, f := range folders {
		if f.SpecialUse == "" {
			continue
		}
		cur, seen := best[f.SpecialUse]
		if !seen || rank[f.SpecialUseSource] > rank[cur.SpecialUseSource] {
			best[f.SpecialUse] = f
		}
	}
	out := make(map[string]string, len(best))
	for role, f := range best {
		out[role] = f.Name
	}
	return out
}

// delimiterString renders a LIST delimiter; 0 means the server sent none.
func delimiterString(d rune) string {
	if d == 0 {
		return ""
	}
	return string(d)
}

// attrStrings renders LIST attributes for the IPC payload.
func attrStrings(attrs []imap.MailboxAttr) []string {
	if len(attrs) == 0 {
		return nil
	}
	out := make([]string, len(attrs))
	for i, a := range attrs {
		out[i] = string(a)
	}
	return out
}
