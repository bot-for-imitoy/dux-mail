package daemon

import (
	"fmt"
	"strings"

	"duxmail/internal/config"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// Folder operations share three hazards that the handlers below make explicit:
//
//  1. INBOX is special (RFC 7044): renaming or deleting it breaks every client
//     that assumes it exists. Both are refused outright, never merely
//     "confirmation-gated".
//  2. IMAP RENAME is not atomic and is not guaranteed to preserve UIDVALIDITY.
//     A rename is therefore followed by a fresh LIST, and a changed
//     UIDVALIDITY means every cached UID for that mailbox is worthless.
//  3. Deleting a mailbox that still holds mail is destructive: it needs an
//     explicit confirmation, and the commands are previewed first.

// beginFolderOp claims the per-account mutation slot or reports a conflict.
func (d *Daemon) beginFolderOp(email, op string) *ipc.Error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.folderBusy == nil {
		d.folderBusy = map[string]string{}
	}
	if cur, busy := d.folderBusy[email]; busy {
		return &ipc.Error{
			Code:    ipc.CodeConflict,
			Message: fmt.Sprintf("another folder operation is still running: %s", cur),
			Hint:    "wait for it to finish, then retry",
		}
	}
	d.folderBusy[email] = op
	return nil
}

// endFolderOp releases the mutation slot.
func (d *Daemon) endFolderOp(email string) {
	d.mu.Lock()
	delete(d.folderBusy, email)
	d.mu.Unlock()
}

// resolveAccount resolves the request's account before any network work, so a
// cached folder list can still be served when the server is down.
func (d *Daemon) resolveAccount(key string) (*config.Account, *ipc.Error) {
	acc, err := d.resolver.Resolve(key)
	if err != nil {
		return nil, d.wrapMailError(err, nil, key)
	}
	return acc, nil
}

// handleFoldersList implements `folders.list`.
//
// The live LIST is authoritative; the per-account config cache is both the
// offline fallback and the place where hand-written role overrides live.
// `refresh` means "insist on server truth": it disables the cache fallback.
func (d *Daemon) handleFoldersList(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.FoldersListParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	acc, e := d.resolveAccount(p.Account)
	if e != nil {
		return nil, e
	}

	var folders []mail.Folder
	_, err := d.call(acc.Email, func(c *mail.Client) error {
		fs, err := c.Folders()
		if err != nil {
			return err
		}
		folders = fs
		return nil
	})
	if err != nil {
		if p.Refresh {
			return nil, d.wrapMailError(err, acc, p.Account)
		}
		if data, ok := d.cachedFolders(acc, err); ok {
			return data, nil
		}
		return nil, d.wrapMailError(err, acc, p.Account)
	}

	d.applyRoleOverrides(acc, folders)
	if perr := d.persistFolders(acc, folders); perr != nil {
		d.log.Printf("folders: cache update for %s failed: %v", acc.Email, perr)
	}

	return ipc.FoldersListData{
		Account: acc.Email,
		Folders: toFolderInfos(folders),
		Special: specialNames(folders),
	}, nil
}

// cachedFolders renders the config cache as a degraded folders.list answer.
func (d *Daemon) cachedFolders(acc *config.Account, cause error) (ipc.FoldersListData, bool) {
	fc, ok := d.resolver.Folders(acc.Email)
	if !ok || len(fc.Mailboxes) == 0 {
		return ipc.FoldersListData{}, false
	}
	infos := make([]ipc.FolderInfo, 0, len(fc.Mailboxes))
	for _, name := range fc.MailboxNames() {
		box := fc.Mailboxes[name]
		infos = append(infos, ipc.FolderInfo{
			Name:        name,
			SpecialUse:  box.SpecialUse,
			UIDValidity: box.UIDValidity,
			Messages:    box.Messages,
			Source:      cacheSource(box.SpecialUse),
		})
	}
	special := ipc.SpecialUseNames{}
	for _, r := range fc.Roles() {
		switch r.Role {
		case "drafts":
			special.Drafts = r.Name
		case "sent":
			special.Sent = r.Name
		case "trash":
			special.Trash = r.Name
		case "junk":
			special.Junk = r.Name
		case "archive":
			special.Archive = r.Name
		}
	}
	return ipc.FoldersListData{
		Account: acc.Email,
		Folders: infos,
		Special: special,
		Cached:  true,
		Warning: "IMAP server unreachable; showing the cached folder list (" + cause.Error() + ")",
	}, true
}

// cacheSource labels a role that came out of config.toml.
func cacheSource(role string) string {
	if role == "" {
		return ""
	}
	return "config"
}

// handleFolderCreate implements `folders.create`.
func (d *Daemon) handleFolderCreate(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.FoldersCreateParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "name is required"}
	}
	acc, e := d.resolveAccount(p.Account)
	if e != nil {
		return nil, e
	}
	if e := d.beginFolderOp(acc.Email, "create "+name); e != nil {
		return nil, e
	}
	defer d.endFolderOp(acc.Email)

	plan := []string{
		"CREATE " + imapQuote(name),
		"STATUS " + imapQuote(name) + " (UIDVALIDITY MESSAGES)",
	}
	if p.DryRun {
		return ipc.FolderMutationData{Account: acc.Email, Name: name, Plan: plan, DryRun: true}, nil
	}

	var folders []mail.Folder
	var st mail.MailboxStatus
	_, err := d.call(acc.Email, func(c *mail.Client) error {
		if err := c.CreateMailbox(name); err != nil {
			return err
		}
		got, err := c.MailboxStatus(name)
		if err != nil {
			return err
		}
		st = got
		fs, err := c.Folders()
		if err != nil {
			return err
		}
		folders = fs
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}
	d.applyRoleOverrides(acc, folders)
	if perr := d.persistFolders(acc, folders); perr != nil {
		d.log.Printf("folders: cache update after create failed: %v", perr)
	}
	return ipc.FolderMutationData{
		Account:          acc.Email,
		Name:             name,
		UIDValidityAfter: st.UIDValidity,
		CacheInvalidated: false,
		Plan:             plan,
	}, nil
}

// handleFolderRename implements `folders.rename`.
//
// The order matters: STATUS the source, RENAME, then re-LIST and compare the
// destination's UIDVALIDITY against the source's. Only then is it safe to say
// whether cached message UIDs survived.
func (d *Daemon) handleFolderRename(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.FoldersRenameParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	from, to := strings.TrimSpace(p.From), strings.TrimSpace(p.To)
	switch {
	case from == "" || to == "":
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "from and to are required"}
	case from == to:
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "from and to are identical", Hint: "nothing to do"}
	case mail.IsINBOX(from) || mail.IsINBOX(to):
		return nil, &ipc.Error{
			Code:    ipc.CodeConflict,
			Message: "INBOX cannot be renamed",
			Hint:    "INBOX has special UID semantics (RFC 7044); move or rename its child folders instead",
		}
	}

	acc, e := d.resolveAccount(p.Account)
	if e != nil {
		return nil, e
	}
	if e := d.beginFolderOp(acc.Email, "rename "+from); e != nil {
		return nil, e
	}
	defer d.endFolderOp(acc.Email)

	plan := []string{
		"STATUS " + imapQuote(from) + " (UIDVALIDITY)",
		"RENAME " + imapQuote(from) + " " + imapQuote(to),
		`LIST "" "*"`,
		"STATUS " + imapQuote(to) + " (UIDVALIDITY MESSAGES)",
	}

	var (
		before  mail.MailboxStatus
		after   mail.MailboxStatus
		afterPk []mail.Folder
		foundTo bool
	)
	_, err := d.call(acc.Email, func(c *mail.Client) error {
		st, err := c.MailboxStatus(from)
		if err != nil {
			return err
		}
		before = st
		if p.DryRun {
			return nil
		}
		if err := c.RenameMailbox(from, to); err != nil {
			return err
		}
		// IMAP RENAME is not atomic: never trust the local view, re-list.
		folders, err := c.Folders()
		if err != nil {
			return err
		}
		afterPk = folders
		for _, f := range folders {
			if f.Name == to {
				foundTo = true
				after = mail.MailboxStatus{UIDValidity: f.UIDValidity, Messages: f.Messages, Unseen: f.Unseen}
			}
		}
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}

	if p.DryRun {
		return ipc.FolderMutationData{
			Account:           acc.Email,
			Name:              to,
			OldName:           from,
			UIDValidityBefore: before.UIDValidity,
			Plan:              plan,
			DryRun:            true,
		}, nil
	}

	// Unknown UIDVALIDITY on either side is treated as "changed": losing a
	// cache is cheap, showing stale UIDs to the UI is not.
	invalidated := !foundTo || before.UIDValidity == 0 ||
		after.UIDValidity == 0 || after.UIDValidity != before.UIDValidity

	if invalidated {
		if _, ferr := d.resolver.ForgetMailbox(acc.Email, from); ferr != nil {
			d.log.Printf("folders: clearing cache for %q failed: %v", from, ferr)
		}
		if _, ferr := d.resolver.ForgetMailbox(acc.Email, to); ferr != nil {
			d.log.Printf("folders: clearing cache for %q failed: %v", to, ferr)
		}
		// The connection's selected-mailbox state may refer to the old name.
		d.dropSession(acc.Email)
	}
	if len(afterPk) > 0 {
		d.applyRoleOverrides(acc, afterPk)
		if perr := d.persistFolders(acc, afterPk); perr != nil {
			d.log.Printf("folders: cache update after rename failed: %v", perr)
		}
	}

	return ipc.FolderMutationData{
		Account:           acc.Email,
		Name:              to,
		OldName:           from,
		UIDValidityBefore: before.UIDValidity,
		UIDValidityAfter:  after.UIDValidity,
		CacheInvalidated:  invalidated,
		Plan:              plan,
	}, nil
}

// handleFolderDelete implements `folders.delete`.
//
// A mailbox that still holds messages needs `confirmed`; the dry run reports
// the message count so the operator can see what would be destroyed.
func (d *Daemon) handleFolderDelete(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.FoldersDeleteParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	name := strings.TrimSpace(p.Name)
	switch {
	case name == "":
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "name is required"}
	case mail.IsINBOX(name):
		return nil, &ipc.Error{
			Code:    ipc.CodeConflict,
			Message: "INBOX cannot be deleted",
			Hint:    "IMAP has no way to recreate INBOX; delete its child folders instead",
		}
	}

	acc, e := d.resolveAccount(p.Account)
	if e != nil {
		return nil, e
	}
	if e := d.beginFolderOp(acc.Email, "delete "+name); e != nil {
		return nil, e
	}
	defer d.endFolderOp(acc.Email)

	var before mail.MailboxStatus
	_, err := d.call(acc.Email, func(c *mail.Client) error {
		st, err := c.MailboxStatus(name)
		if err != nil {
			return err
		}
		before = st
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}

	plan := []string{
		"STATUS " + imapQuote(name) + " (MESSAGES)",
		"DELETE " + imapQuote(name),
	}

	// A dry run destroys nothing, so it is never gated: it is the preview the
	// operator reads *before* confirming. The message count is in the plan.
	if p.DryRun {
		if before.Messages > 0 {
			plan = append(plan, fmt.Sprintf("# destructive: %d message(s) would be lost", before.Messages))
		}
		return ipc.FolderMutationData{
			Account:           acc.Email,
			Name:              name,
			UIDValidityBefore: before.UIDValidity,
			Plan:              plan,
			DryRun:            true,
		}, nil
	}
	if before.Messages > 0 && !p.Confirmed {
		return nil, &ipc.Error{
			Code:    ipc.CodeConflict,
			Message: fmt.Sprintf("mailbox %q still holds %d message(s)", name, before.Messages),
			Hint:    "deleting it destroys that mail; re-run with --yes (CLI) or confirm in the dialog",
		}
	}

	_, err = d.call(acc.Email, func(c *mail.Client) error {
		return c.DeleteMailbox(name)
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}

	if _, ferr := d.resolver.ForgetMailbox(acc.Email, name); ferr != nil {
		d.log.Printf("folders: clearing cache for %q failed: %v", name, ferr)
	}
	d.dropSession(acc.Email)

	return ipc.FolderMutationData{
		Account:           acc.Email,
		Name:              name,
		UIDValidityBefore: before.UIDValidity,
		CacheInvalidated:  true,
		Plan:              plan,
	}, nil
}

// applyRoleOverrides lets config.toml correct or supply a role, without
// overriding a live RFC 6154 attribute.
func (d *Daemon) applyRoleOverrides(acc *config.Account, folders []mail.Folder) {
	fc, ok := d.resolver.Folders(acc.Email)
	if !ok {
		return
	}
	for _, role := range []string{"drafts", "sent", "trash", "junk", "archive"} {
		name := fc.Role(role)
		if name == "" {
			continue
		}
		for i := range folders {
			if folders[i].Name != name || folders[i].SpecialUseSource == "server" {
				continue
			}
			folders[i].SpecialUse = role
			folders[i].SpecialUseSource = "config"
			break
		}
	}
}

// persistFolders rewrites the per-account cache from a fresh LIST.
//
// Roles learned from the server are pinned; anything else stays derived, so a
// provider that starts advertising SPECIAL-USE is picked up automatically.
// Existing hand-written overrides survive as long as their folder still
// exists and the server does not contradict them.
func (d *Daemon) persistFolders(acc *config.Account, folders []mail.Folder) error {
	prev, _ := d.resolver.Folders(acc.Email)

	fc := &config.FolderCache{Mailboxes: make(map[string]config.MailboxCache, len(folders))}
	for _, f := range folders {
		fc.Mailboxes[f.Name] = config.MailboxCache{
			UIDValidity: f.UIDValidity,
			Messages:    f.Messages,
			SpecialUse:  f.SpecialUse,
		}
		if f.SpecialUse != "" && f.SpecialUseSource == "server" {
			fc.SetRole(f.SpecialUse, f.Name)
		}
	}
	for _, role := range []string{"drafts", "sent", "trash", "junk", "archive"} {
		name := prev.Role(role)
		if name == "" || fc.Role(role) != "" {
			continue
		}
		if _, exists := fc.Mailboxes[name]; exists {
			fc.SetRole(role, name)
		}
	}
	return d.resolver.SaveFolders(acc.Email, fc)
}

// toFolderInfos maps the mail layer to the IPC payload.
func toFolderInfos(folders []mail.Folder) []ipc.FolderInfo {
	out := make([]ipc.FolderInfo, len(folders))
	for i, f := range folders {
		out[i] = ipc.FolderInfo{
			Name:        f.Name,
			Delimiter:   f.Delimiter,
			Attributes:  f.Attributes,
			SpecialUse:  f.SpecialUse,
			UIDValidity: f.UIDValidity,
			Messages:    f.Messages,
			Unseen:      f.Unseen,
			Source:      f.SpecialUseSource,
		}
	}
	return out
}

// specialNames projects the best role → name map onto the IPC payload.
func specialNames(folders []mail.Folder) ipc.SpecialUseNames {
	var out ipc.SpecialUseNames
	for role, name := range mail.RoleNames(folders) {
		switch role {
		case "drafts":
			out.Drafts = name
		case "sent":
			out.Sent = name
		case "trash":
			out.Trash = name
		case "junk":
			out.Junk = name
		case "archive":
			out.Archive = name
		}
	}
	return out
}

// imapQuote renders a mailbox name as an IMAP quoted string.
func imapQuote(name string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
}
