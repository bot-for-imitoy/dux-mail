package daemon

import (
	"fmt"
	"strings"
	"time"

	"duxmail/internal/config"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// handleDraftSave implements `draft.save`.
//
// Saving a draft is never sending it: this path uses IMAP APPEND only, and the
// SMTP guard rails (allowlist, dry run, --yes) apply exclusively to `send`.
// The two must not share a code path, or a draft save could one day deliver.
//
// Replacement order is the part that matters:
//
//  1. APPEND the new copy and confirm it landed;
//  2. only then remove the old copy (a specific UID, or every copy sharing the
//     Message-ID when the client lost the UID).
//
// Reversing that order would delete the old draft before the new one exists,
// so a failure in between would lose the text. With this order, a failed
// removal leaves an extra draft on the server: recoverable, visible, and
// reported in Warning.
func (d *Daemon) handleDraftSave(req *ipc.Request, emit ipc.EventEmitter) (any, *ipc.Error) {
	var p ipc.DraftSaveParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	acc, e := d.resolveAccount(p.Account)
	if e != nil {
		return nil, e
	}

	mailbox := strings.TrimSpace(p.Mailbox)
	if mailbox == "" {
		mailbox = mail.DraftMailbox(d.resolver, acc.Email)
	}

	draft := mail.BuildDraftFromAccount(acc, mail.Draft{
		To:        p.To,
		CC:        p.CC,
		BCC:       p.BCC,
		Subject:   p.Subject,
		Body:      p.Body,
		InReplyTo: p.InReplyTo,
		MessageID: p.MessageID,
	})
	raw, rerr := mail.RenderDraft(&draft)
	if rerr != nil {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: rerr.Error()}
	}

	intDate := draft.Date.Format(time.RFC1123Z)
	data := ipc.DraftSaveData{
		Account:   acc.Email,
		Mailbox:   mailbox,
		MessageID: draft.MessageID,
		DryRun:    p.DryRun,
		Plan:      draftPlan(mailbox, intDate, len(raw), p.UID),
	}

	if p.DryRun {
		data.Preview = string(raw)
		return data, nil
	}
	if !p.Confirmed {
		return nil, &ipc.Error{
			Code:    ipc.CodeNotConfirmed,
			Message: "draft.save stores the message in the mailbox and needs explicit confirmation",
			Hint:    "re-run with --yes (CLI); drafts never go through SMTP",
		}
	}

	if e := d.beginFolderOp(acc.Email, "draft.save"); e != nil {
		return nil, e
	}
	defer d.endFolderOp(acc.Email)

	var (
		appended mail.DraftAppendResult
		replaced bool
		warnings []string
	)
	_, err := d.call(acc.Email, func(c *mail.Client) error {
		res, aerr := c.AppendDraft(mailbox, raw, draft.Date)
		if aerr != nil {
			return aerr
		}
		appended = res

		// Everything below happens only once the new copy is safely stored.
		old := []uint32{}
		if p.UID != 0 {
			old = append(old, p.UID)
		} else {
			found, serr := c.FindByMessageID(mailbox, draft.MessageID)
			if serr != nil {
				warnings = append(warnings, fmt.Sprintf(
					"draft saved as uid %d, but older copies could not be looked up by Message-ID: %v",
					appended.UID, serr))
			} else {
				for _, uid := range found {
					if appended.HasUID && uid == appended.UID {
						continue
					}
					old = append(old, uid)
				}
			}
		}

		for _, uid := range old {
			if derr := c.DeleteMessage(mailbox, uid); derr != nil {
				warnings = append(warnings, fmt.Sprintf(
					"new draft is stored as uid %d, but removing the older copy (uid %d) failed: %v — the extra copy remains in %q and can be removed manually",
					appended.UID, uid, derr, mailbox))
				continue
			}
			replaced = true
		}
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}

	data.UID = appended.UID
	data.UIDValidity = appended.UIDValidity
	data.Replaced = replaced

	// The local pointer is a convenience, not the truth. If writing it fails the
	// draft is still on the server, and the next save finds it by Message-ID.
	if serr := d.resolver.SaveDraft(acc.Email, config.DraftState{
		Mailbox:     mailbox,
		UID:         appended.UID,
		UIDValidity: appended.UIDValidity,
		MessageID:   draft.MessageID,
		Updated:     time.Now().Format(time.RFC3339),
	}); serr != nil {
		data.Reconcile = true
		warnings = append(warnings, "the draft is stored on the server, but the local record could not be written ("+
			serr.Error()+"); the next save reconciles by Message-ID")
	}
	data.Warning = strings.Join(warnings, "; ")

	emit(ipc.EventDraftSaved, ipc.DraftSavedData{
		Mailbox:     mailbox,
		UID:         appended.UID,
		UIDValidity: appended.UIDValidity,
		MessageID:   draft.MessageID,
	})
	return data, nil
}

// draftPlan renders the command order for a save.
func draftPlan(mailbox, intDate string, size int, oldUID uint32) []string {
	plan := []string{
		fmt.Sprintf("APPEND %s (\\Draft) %q {%d}", imapQuote(mailbox), intDate, size),
	}
	if oldUID != 0 {
		plan = append(plan,
			fmt.Sprintf("UID STORE %d +FLAGS (\\Deleted)", oldUID),
			fmt.Sprintf("UID EXPUNGE %d", oldUID))
	} else {
		plan = append(plan,
			"UID SEARCH HEADER Message-ID <message-id>",
			"# then, for each older copy: UID STORE +FLAGS (\\Deleted) and UID EXPUNGE")
	}
	return plan
}
