package config

import (
	"fmt"
	"sort"
	"strings"
)

// MailboxCache is what dux-mail remembers about one mailbox between runs.
//
// UIDValidity is the IMAP-level fingerprint of a mailbox's UID space. IMAP
// renames are not atomic, so after a rename the daemon re-LISTs and compares
// this value; when it changes, every cached UID for that mailbox is worthless
// and is dropped.
type MailboxCache struct {
	UIDValidity uint32 `toml:"uid_validity"`
	Messages    uint32 `toml:"messages,omitempty"`
	// SpecialUse records the role dux-mail resolved: "drafts", "sent",
	// "trash", "junk", "archive" or "".
	SpecialUse string `toml:"special_use,omitempty"`
}

// FolderCache is the per-account folder memory written to config.toml:
//
//	[folders."bot@example.test"]
//	drafts = "Drafts"          # hand-editable override
//	sent   = "Sent"
//
//	[folders."bot@example.test".mailboxes."INBOX"]
//	uid_validity = 1728000000
//	messages = 4
type FolderCache struct {
	Drafts  string `toml:"drafts,omitempty"`
	Sent    string `toml:"sent,omitempty"`
	Trash   string `toml:"trash,omitempty"`
	Junk    string `toml:"junk,omitempty"`
	Archive string `toml:"archive,omitempty"`

	Mailboxes map[string]MailboxCache `toml:"mailboxes,omitempty"`
}

// Role returns the configured name for a special-use role, or "".
func (c *FolderCache) Role(role string) string {
	if c == nil {
		return ""
	}
	switch role {
	case "drafts":
		return c.Drafts
	case "sent":
		return c.Sent
	case "trash":
		return c.Trash
	case "junk":
		return c.Junk
	case "archive":
		return c.Archive
	default:
		return ""
	}
}

// SetRole records the name for a special-use role.
func (c *FolderCache) SetRole(role, name string) {
	switch role {
	case "drafts":
		c.Drafts = name
	case "sent":
		c.Sent = name
	case "trash":
		c.Trash = name
	case "junk":
		c.Junk = name
	case "archive":
		c.Archive = name
	}
}

// clone returns a deep copy so callers never mutate the loaded config in place
// by accident.
func (c *FolderCache) clone() *FolderCache {
	if c == nil {
		return &FolderCache{}
	}
	out := *c
	if c.Mailboxes != nil {
		out.Mailboxes = make(map[string]MailboxCache, len(c.Mailboxes))
		for k, v := range c.Mailboxes {
			out.Mailboxes[k] = v
		}
	}
	return &out
}

// accountKey normalises an account identifier for use as a config table key.
func accountKey(account string) string {
	return strings.ToLower(strings.TrimSpace(account))
}

// Folders returns a copy of the cached folders for account.
func (r *Resolver) Folders(account string) (*FolderCache, bool) {
	key := accountKey(account)
	r.mu.Lock()
	defer r.mu.Unlock()
	fc, ok := r.cfg.Folders[key]
	if !ok {
		return &FolderCache{}, false
	}
	return fc.clone(), true
}

// SaveFolders replaces the cached folders for account and persists them.
//
// A missing config path (tests) keeps the value in memory only.
func (r *Resolver) SaveFolders(account string, fc *FolderCache) error {
	key := accountKey(account)
	if key == "" {
		return fmt.Errorf("save folders: empty account")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cfg.Folders == nil {
		r.cfg.Folders = map[string]*FolderCache{}
	}
	r.cfg.Folders[key] = fc.clone()
	if r.path == "" {
		return nil
	}
	if err := r.cfg.Save(r.path); err != nil {
		return fmt.Errorf("save folders for %s: %w", key, err)
	}
	return nil
}

// ForgetMailbox drops the cached state of one mailbox, which is what a rename
// or delete does to that folder's local message cache.
func (r *Resolver) ForgetMailbox(account, mailbox string) (bool, error) {
	key := accountKey(account)
	r.mu.Lock()
	defer r.mu.Unlock()
	fc, ok := r.cfg.Folders[key]
	if !ok || fc.Mailboxes == nil {
		return false, nil
	}
	if _, had := fc.Mailboxes[mailbox]; !had {
		return false, nil
	}
	delete(fc.Mailboxes, mailbox)
	if r.path == "" {
		return true, nil
	}
	if err := r.cfg.Save(r.path); err != nil {
		return true, fmt.Errorf("forget mailbox %s: %w", mailbox, err)
	}
	return true, nil
}

// FolderRole describes one role → name mapping for reporting.
type FolderRole struct {
	Role string
	Name string
}

// Roles lists the special-use names in a stable order.
func (c *FolderCache) Roles() []FolderRole {
	out := []FolderRole{}
	for _, role := range []string{"drafts", "sent", "trash", "junk", "archive"} {
		if name := c.Role(role); name != "" {
			out = append(out, FolderRole{Role: role, Name: name})
		}
	}
	return out
}

// MailboxNames lists the cached mailbox names, sorted.
func (c *FolderCache) MailboxNames() []string {
	out := make([]string, 0, len(c.Mailboxes))
	for name := range c.Mailboxes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// DraftState is the local pointer to one account's current draft.
//
// It is advisory: the server is authoritative. When the local record is
// missing or stale, a save falls back to a Message-ID search and rewrites it,
// which is why a failed local write cannot lose a draft.
type DraftState struct {
	Mailbox     string `toml:"mailbox"`
	UID         uint32 `toml:"uid,omitempty"`
	UIDValidity uint32 `toml:"uid_validity,omitempty"`
	MessageID   string `toml:"message_id"`
	Updated     string `toml:"updated,omitempty"`
}

// Draft returns the local draft pointer for account.
func (r *Resolver) Draft(account string) (DraftState, bool) {
	key := accountKey(account)
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.cfg.Drafts[key]
	if !ok || st == nil {
		return DraftState{}, false
	}
	return *st, true
}

// SaveDraft records where the account's current draft lives.
func (r *Resolver) SaveDraft(account string, st DraftState) error {
	key := accountKey(account)
	if key == "" {
		return fmt.Errorf("save draft state: empty account")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cfg.Drafts == nil {
		r.cfg.Drafts = map[string]*DraftState{}
	}
	copied := st
	r.cfg.Drafts[key] = &copied
	if r.path == "" {
		return nil
	}
	if err := r.cfg.Save(r.path); err != nil {
		return fmt.Errorf("save draft state for %s: %w", key, err)
	}
	return nil
}
