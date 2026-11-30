package mail

import (
	"fmt"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ListOptions controls Inbox listing.
type ListOptions struct {
	Mailbox string // defaults to INBOX
	Limit   int    // most recent N messages; 0 means default 20
	Unseen  bool   // only unread messages
}

// ListResult is the outcome of a listing request.
type ListResult struct {
	Mailbox  string    `json:"mailbox"`
	Total    uint32    `json:"total"`
	Messages []Summary `json:"messages"`
	Fetched  time.Time `json:"fetched_at"`
	// Source records where this data came from: "env" for a real account or
	// "demo" for the built-in fake server. Empty means unspecified.
	Source string `json:"source,omitempty"`
}

// List returns the most recent messages of a mailbox, newest first.
func (cl *Client) List(opts ListOptions) (*ListResult, error) {
	mailbox := opts.Mailbox
	if mailbox == "" {
		mailbox = "INBOX"
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	sel, err := cl.Select(mailbox)
	if err != nil {
		return nil, err
	}
	res := &ListResult{Mailbox: mailbox, Total: sel.NumMessages, Fetched: time.Now()}
	if sel.NumMessages == 0 {
		return res, nil
	}

	// IMAP sequence numbers are 1-based and ordered by arrival, not by the
	// Date header, and the two can disagree (imported mail, clock skew on the
	// sending side). Fetch a wider window than requested, then sort by date
	// and truncate, so `--limit N` really means "the N newest".
	window := limit * 4
	if window < 50 {
		window = 50
	}
	hi := sel.NumMessages
	var lo uint32 = 1
	if uint32(window) < hi {
		lo = hi - uint32(window) + 1
	}

	var seqSet imap.SeqSet
	seqSet.AddRange(lo, hi)

	fetchOpts := &imap.FetchOptions{
		UID:          true,
		Envelope:     true,
		Flags:        true,
		InternalDate: true,
		RFC822Size:   true,
		BodyStructure: &imap.FetchItemBodyStructure{
			Extended: true,
		},
	}

	bufs, err := cl.c.Fetch(seqSet, fetchOpts).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch %s: %w", mailbox, maskErr(err, cl.account.Password))
	}

	msgs := make([]Summary, 0, len(bufs))
	for _, buf := range bufs {
		if buf == nil {
			continue
		}
		s := summaryFromBuffer(buf)
		if opts.Unseen && s.Seen {
			continue
		}
		msgs = append(msgs, s)
	}
	// Newest first: sort by date, falling back to descending UID.
	sortSummariesDesc(msgs)
	if len(msgs) > limit {
		msgs = msgs[:limit]
	}
	res.Messages = msgs
	return res, nil
}

func sortSummariesDesc(msgs []Summary) {
	// Insertion sort: lists are tiny (<= a few hundred) and this keeps the
	// comparator total in the presence of equal timestamps.
	for i := 1; i < len(msgs); i++ {
		cur := msgs[i]
		j := i - 1
		for j >= 0 && before(cur, msgs[j]) {
			msgs[j+1] = msgs[j]
			j--
		}
		msgs[j+1] = cur
	}
}

// before reports whether a should sort before b (newest first).
func before(a, b Summary) bool {
	if !a.Date.Equal(b.Date) {
		return a.Date.After(b.Date)
	}
	return a.UID > b.UID
}

// FetchMessage downloads and parses one message by UID.
//
// The message is fetched with BODY.PEEK[] so that merely reading it does not
// alter the \Seen flag; callers that want to mark it read do so explicitly.
func (cl *Client) FetchMessage(mailbox string, uid uint32) (*Message, error) {
	if mailbox == "" {
		mailbox = "INBOX"
	}
	if uid == 0 {
		return nil, fmt.Errorf("fetch message: uid must be non-zero")
	}
	if _, err := cl.Select(mailbox); err != nil {
		return nil, err
	}

	set := imap.UIDSetNum(imap.UID(uid))
	fetchOpts := &imap.FetchOptions{
		UID:          true,
		Envelope:     true,
		Flags:        true,
		InternalDate: true,
		RFC822Size:   true,
		BodySection: []*imap.FetchItemBodySection{
			{Peek: true},
		},
	}

	bufs, err := cl.c.Fetch(set, fetchOpts).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch uid %d: %w", uid, maskErr(err, cl.account.Password))
	}
	if len(bufs) == 0 || bufs[0] == nil {
		return nil, fmt.Errorf("message uid %d not found in %s", uid, mailbox)
	}
	buf := bufs[0]
	sum := summaryFromBuffer(buf)
	if len(buf.BodySection) == 0 {
		return nil, fmt.Errorf("message uid %d returned no body", uid)
	}
	msg, err := parseMessage(buf.BodySection[0].Bytes, sum)
	if err != nil {
		return nil, err
	}
	// The parsed headers are authoritative when the envelope was empty.
	if msg.Subject == "" && buf.Envelope == nil {
		msg.Subject = "(no subject)"
	}
	return msg, nil
}

// Mailboxes returns the flat list of mailbox names.
func (cl *Client) Mailboxes() ([]string, error) {
	list, err := cl.ListMailboxes("*")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list))
	for _, m := range list {
		names = append(names, m.Mailbox)
	}
	return names, nil
}

// Compile-time assertion that we use the client type consistently.
var _ = (*imapclient.Client)(nil)

// MarkSeen sets the \Seen flag on one message.
func (cl *Client) MarkSeen(mailbox string, uid uint32) error {
	return cl.SetSeen(mailbox, uid, true)
}

// SetSeen adds or removes \Seen on one message.
//
// This is the explicit counterpart to FetchMessage, which uses BODY.PEEK[] and
// therefore never changes flags on its own.
func (cl *Client) SetSeen(mailbox string, uid uint32, seen bool) error {
	op := imap.StoreFlagsAdd
	if !seen {
		op = imap.StoreFlagsDel
	}
	return cl.setFlags(mailbox, uid, op, []imap.Flag{imap.FlagSeen})
}

// setFlags applies one STORE operation to a single message.
func (cl *Client) setFlags(mailbox string, uid uint32, op imap.StoreFlagsOp, flags []imap.Flag) error {
	if mailbox == "" {
		mailbox = "INBOX"
	}
	if uid == 0 {
		return fmt.Errorf("set flags: uid must be non-zero")
	}
	if _, err := cl.Select(mailbox); err != nil {
		return err
	}
	set := imap.UIDSetNum(imap.UID(uid))
	storeFlags := &imap.StoreFlags{Op: op, Silent: true, Flags: flags}
	if err := cl.c.Store(set, storeFlags, nil).Close(); err != nil {
		return fmt.Errorf("imap store uid %d: %w", uid, maskErr(err, cl.account.Password))
	}
	return nil
}

// UnseenCount returns how many messages in the mailbox lack \Seen.
//
// It uses STATUS rather than a full listing so it is cheap enough to call
// around an operation to prove it had no side effects.
func (cl *Client) UnseenCount(mailbox string) (uint32, error) {
	if mailbox == "" {
		mailbox = "INBOX"
	}
	data, err := cl.c.Status(mailbox, &imap.StatusOptions{NumUnseen: true}).Wait()
	if err != nil {
		return 0, fmt.Errorf("imap status %q: %w", mailbox, maskErr(err, cl.account.Password))
	}
	if data.NumUnseen == nil {
		return 0, fmt.Errorf("imap status %q: server did not report UNSEEN", mailbox)
	}
	return *data.NumUnseen, nil
}
