package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"

	"duxmail/internal/config"
)

// Draft is a message dux-mail stores in a drafts mailbox.
//
// It is deliberately separate from Outgoing: a draft never reaches SMTP, and
// the fields here are the ones RFC 5322 needs to make the message editable
// again in any client (From/To/Subject/Date/Message-ID plus a text body).
type Draft struct {
	From      string
	FromName  string
	To        []string
	CC        []string
	BCC       []string
	Subject   string
	Body      string
	InReplyTo string
	// MessageID is the RFC 5322 Message-ID, with angle brackets.
	MessageID string
	Date      time.Time
}

// NewDraftMessageID mints a Message-ID for a draft.
//
// The domain comes from the sender, so providers that validate Message-ID
// domains accept the draft. Randomness, not a counter, keeps two clients from
// colliding.
func NewDraftMessageID(from string) string {
	domain := "dux-mail.local"
	if i := strings.LastIndex(from, "@"); i >= 0 && i+1 < len(from) {
		domain = strings.Trim(from[i+1:], "> ")
	}
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "<" + hex.EncodeToString(buf[:]) + "." + fmt.Sprint(time.Now().UnixNano()) + "@" + domain + ">"
	}
	return "<" + fmt.Sprint(time.Now().UnixNano()) + "@" + domain + ">"
}

// RenderDraft serialises a draft with go-message.
//
// Headers go through go-message's RFC 2047 encoder, so a Chinese subject or
// display name is written as encoded-words rather than raw UTF-8. The body is
// text/plain; charset=utf-8, quoted-printable: readable in any client and
// byte-safe on the wire.
func RenderDraft(d *Draft) ([]byte, error) {
	if strings.TrimSpace(d.From) == "" {
		return nil, fmt.Errorf("draft: sender address is required")
	}
	date := d.Date
	if date.IsZero() {
		date = time.Now()
	}
	messageID := d.MessageID
	if messageID == "" {
		messageID = NewDraftMessageID(d.From)
	}
	// Report the identity back to the caller: the daemon returns it and later
	// saves use it to find and replace this draft.
	d.MessageID = messageID

	fromName := d.FromName
	if fromName == "" {
		fromName = d.From
	}

	var h gomail.Header
	h.SetAddressList("From", []*gomail.Address{{Name: fromName, Address: d.From}})
	if len(d.To) > 0 {
		h.SetAddressList("To", addressObjects(d.To))
	}
	if len(d.CC) > 0 {
		h.SetAddressList("Cc", addressObjects(d.CC))
	}
	if len(d.BCC) > 0 {
		h.SetAddressList("Bcc", addressObjects(d.BCC))
	}
	if strings.TrimSpace(d.Subject) != "" {
		h.SetSubject(d.Subject)
	}
	h.SetDate(date)
	// SetMessageID adds the angle brackets itself; our Draft.MessageID keeps
	// them because that is what clients see and search for.
	h.SetMessageID(strings.TrimSuffix(strings.TrimPrefix(messageID, "<"), ">"))
	if d.InReplyTo != "" {
		h.Set("In-Reply-To", d.InReplyTo)
	}

	// A draft is a plain-text message, not a multipart/alternative tree: the
	// body is text/plain; charset=utf-8, quoted-printable, and go-message's
	// entity writer applies the encoding named in the header.
	body := strings.ReplaceAll(d.Body, "\r\n", "\n")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "quoted-printable")

	entity, err := message.New(h.Header, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("draft: build message: %w", err)
	}
	var buf bytes.Buffer
	if err := entity.WriteTo(&buf); err != nil {
		return nil, fmt.Errorf("draft: write message: %w", err)
	}
	return buf.Bytes(), nil
}

// addressObjects converts bare addresses to go-message addresses.
func addressObjects(addrs []string) []*gomail.Address {
	out := make([]*gomail.Address, 0, len(addrs))
	for _, a := range addrs {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		out = append(out, &gomail.Address{Address: a})
	}
	return out
}

// DraftAppendResult is what APPEND told us. HasUID is false on servers without
// UIDPLUS (or IMAP4rev2), where APPENDUID is not sent.
type DraftAppendResult struct {
	UID         uint32
	UIDValidity uint32
	HasUID      bool
}

// AppendDraft stores raw in mailbox with exactly the \Draft flag.
//
// \Seen is deliberately absent, and not merely "not added": a draft marked
// seen is indistinguishable from a sent message in most webmail views, which
// is exactly the confusion this must avoid.
func (cl *Client) AppendDraft(mailbox string, raw []byte, when time.Time) (DraftAppendResult, error) {
	if when.IsZero() {
		when = time.Now()
	}
	cmd := cl.c.Append(mailbox, int64(len(raw)), &imap.AppendOptions{
		Flags: []imap.Flag{imap.FlagDraft},
		Time:  when,
	})
	if _, err := cmd.Write(raw); err != nil {
		_ = cmd.Close()
		return DraftAppendResult{}, fmt.Errorf("imap append %q: write: %w", mailbox, maskErr(err, cl.account.Password))
	}
	if err := cmd.Close(); err != nil {
		return DraftAppendResult{}, fmt.Errorf("imap append %q: %w", mailbox, maskErr(err, cl.account.Password))
	}
	data, err := cmd.Wait()
	if err != nil {
		return DraftAppendResult{}, fmt.Errorf("imap append %q: %w", mailbox, maskErr(err, cl.account.Password))
	}
	res := DraftAppendResult{}
	if data != nil && data.UID != 0 {
		res = DraftAppendResult{
			UID:         uint32(data.UID),
			UIDValidity: data.UIDValidity,
			HasUID:      true,
		}
	}
	return res, nil
}

// FindByMessageID returns the UIDs whose Message-ID header matches.
//
// This is the reconciliation path for servers without UIDPLUS: the Message-ID
// is stable across saves, so duplicates can be found and cleaned up even when
// the client lost the UID.
func (cl *Client) FindByMessageID(mailbox, messageID string) ([]uint32, error) {
	if messageID == "" {
		return nil, fmt.Errorf("imap search: empty Message-ID")
	}
	if _, err := cl.Select(mailbox); err != nil {
		return nil, err
	}
	criteria := &imap.SearchCriteria{
		Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: messageID}},
	}
	data, err := cl.c.UIDSearch(criteria, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("imap search %q by Message-ID: %w", mailbox, maskErr(err, cl.account.Password))
	}
	uids := data.AllUIDs()
	out := make([]uint32, len(uids))
	for i, u := range uids {
		out[i] = uint32(u)
	}
	return out, nil
}

// DeleteMessage removes one message: STORE +FLAGS \Deleted, then expunge.
//
// With UIDPLUS this is a surgical UID EXPUNGE, so other messages a user flagged
// deleted in the same mailbox are left alone. Without it, EXPUNGE is the only
// option IMAP offers, and the caller is expected to know that.
func (cl *Client) DeleteMessage(mailbox string, uid uint32) error {
	if uid == 0 {
		return fmt.Errorf("imap delete: uid is required")
	}
	if err := cl.setFlags(mailbox, uid, imap.StoreFlagsAdd, []imap.Flag{imap.FlagDeleted}); err != nil {
		return fmt.Errorf("imap delete %q uid %d: flag \\Deleted: %w", mailbox, uid, err)
	}
	if cl.c.Caps().Has(imap.CapUIDPlus) {
		var set imap.UIDSet
		set.AddNum(imap.UID(uid))
		if _, err := cl.c.UIDExpunge(set).Collect(); err != nil {
			return fmt.Errorf("imap delete %q uid %d: uid expunge: %w", mailbox, uid, maskErr(err, cl.account.Password))
		}
		return nil
	}
	if _, err := cl.c.Expunge().Collect(); err != nil {
		return fmt.Errorf("imap delete %q uid %d: expunge: %w", mailbox, uid, maskErr(err, cl.account.Password))
	}
	return nil
}

// DraftMailbox returns the drafts mailbox for an account: the cached role name
// when known, else the conventional "Drafts".
//
// It never guesses from the network, so a dry run works offline.
func DraftMailbox(res *config.Resolver, account string) string {
	if res != nil {
		if fc, ok := res.Folders(account); ok {
			if name := fc.Role("drafts"); name != "" {
				return name
			}
		}
	}
	return "Drafts"
}

// BuildDraftFromAccount fills in the sender fields every draft needs.
func BuildDraftFromAccount(acc *config.Account, in Draft) Draft {
	out := in
	out.From = acc.Email
	if out.FromName == "" {
		out.FromName = acc.Name
	}
	if out.MessageID == "" {
		out.MessageID = NewDraftMessageID(acc.Email)
	}
	if out.Date.IsZero() {
		out.Date = time.Now()
	}
	return out
}
