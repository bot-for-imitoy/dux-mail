package mail

import (
	"fmt"
	"io"
	"mime"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
)

// Summary is the header-level view of a message used by list views.
type Summary struct {
	UID            uint32    `json:"uid"`
	SeqNum         uint32    `json:"seq"`
	Subject        string    `json:"subject"`
	FromName       string    `json:"from_name"`
	FromAddr       string    `json:"from_addr"`
	To             []string  `json:"to"`
	Date           time.Time `json:"date"`
	Size           int64     `json:"size"`
	Flags          []string  `json:"flags"`
	Seen           bool      `json:"seen"`
	HasAttachments bool      `json:"has_attachments"`
}

// Attachment describes one MIME part of a message.
type Attachment struct {
	Part        int    `json:"part"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Inline      bool   `json:"inline"`
	ContentID   string `json:"content_id,omitempty"`
}

// Message is a fully parsed message.
type Message struct {
	Summary
	MessageID string       `json:"message_id,omitempty"`
	InReplyTo string       `json:"in_reply_to,omitempty"`
	CC        []string     `json:"cc,omitempty"`
	Text      string       `json:"text"`
	HTML      string       `json:"html,omitempty"`
	Attach    []Attachment `json:"attachments,omitempty"`
	// Source mirrors ListResult.Source.
	Source string `json:"source,omitempty"`
}

// addressList flattens IMAP envelope addresses to "Name <addr>" strings.
func addressList(addrs []imap.Address) []string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		addr := a.Addr()
		if addr == "" {
			continue
		}
		if a.Name != "" {
			out = append(out, a.Name+" <"+addr+">")
		} else {
			out = append(out, addr)
		}
	}
	return out
}

// summaryFromBuffer converts a FETCH result into a Summary.
func summaryFromBuffer(buf *imapclient.FetchMessageBuffer) Summary {
	s := Summary{
		UID:    uint32(buf.UID),
		SeqNum: buf.SeqNum,
		Size:   buf.RFC822Size,
		Date:   buf.InternalDate,
	}
	for _, f := range buf.Flags {
		s.Flags = append(s.Flags, string(f))
		if f == imap.FlagSeen {
			s.Seen = true
		}
	}
	if env := buf.Envelope; env != nil {
		s.Subject = env.Subject
		if !env.Date.IsZero() {
			s.Date = env.Date
		}
		if len(env.From) > 0 {
			s.FromName = env.From[0].Name
			s.FromAddr = env.From[0].Addr()
		}
		s.To = addressList(env.To)
	}
	if buf.BodyStructure != nil {
		buf.BodyStructure.Walk(func(path []int, bs imap.BodyStructure) bool {
			if disp := bs.Disposition(); disp != nil && strings.EqualFold(disp.Value, "attachment") {
				s.HasAttachments = true
			}
			return true
		})
	}
	return s
}

// parseMessage extracts the body text, HTML body and attachment metadata from
// raw RFC 5322 bytes.
func parseMessage(raw []byte, sum Summary) (*Message, error) {
	msg := &Message{Summary: sum}

	mr, err := mail.CreateReader(strings.NewReader(string(raw)))
	if err != nil && !message.IsUnknownCharset(err) {
		return nil, fmt.Errorf("parse message: %w", err)
	}
	if mr == nil {
		return msg, nil
	}
	defer mr.Close()

	if id, err := mr.Header.MessageID(); err == nil {
		msg.MessageID = bracketID(id)
	}
	msg.InReplyTo = bracketID(strings.TrimSpace(mr.Header.Get("In-Reply-To")))
	if cc, err := mr.Header.AddressList("Cc"); err == nil {
		for _, a := range cc {
			if a.Address != "" {
				msg.CC = append(msg.CC, a.Address)
			}
		}
	}
	if subj, err := mr.Header.Subject(); err == nil && subj != "" && msg.Subject == "" {
		msg.Subject = subj
	}
	if from, err := mr.Header.AddressList("From"); err == nil && len(from) > 0 && msg.FromAddr == "" {
		msg.FromName = from[0].Name
		msg.FromAddr = from[0].Address
	}
	if d, err := mr.Header.Date(); err == nil && !d.IsZero() && msg.Date.IsZero() {
		msg.Date = d
	}

	part := 0
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil && !message.IsUnknownCharset(err) {
			break
		}
		if p == nil {
			break
		}
		part++

		ct, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		disp, _, _ := mime.ParseMediaType(p.Header.Get("Content-Disposition"))

		switch h := p.Header.(type) {
		case *mail.InlineHeader:
			if strings.HasPrefix(ct, "text/html") {
				if b, rerr := io.ReadAll(p.Body); rerr == nil && msg.HTML == "" {
					msg.HTML = string(b)
				}
			} else if strings.HasPrefix(ct, "text/") {
				if b, rerr := io.ReadAll(p.Body); rerr == nil && msg.Text == "" {
					msg.Text = string(b)
				}
			} else {
				_, _ = io.Copy(io.Discard, p.Body)
			}
		case *mail.AttachmentHeader:
			filename, ferr := h.Filename()
			if ferr != nil || filename == "" {
				filename = fmt.Sprintf("part-%d", part)
			}
			if exts, _ := mime.ExtensionsByType(ct); len(exts) > 0 && !strings.Contains(filename, ".") {
				filename += exts[0]
			}
			avail, size := partSize(p.Body)
			msg.Attach = append(msg.Attach, Attachment{
				Part:        part,
				Filename:    filename,
				ContentType: ct,
				Size:        size,
				Inline:      strings.EqualFold(disp, "inline"),
			})
			_ = avail
		default:
			_, _ = io.Copy(io.Discard, p.Body)
		}
	}
	if msg.Text == "" && msg.HTML != "" {
		msg.Text = htmlToText(msg.HTML)
	}
	return msg, nil
}

// bracketID normalises a message identifier to its canonical <...> form.
// go-message strips the angle brackets when parsing.
func bracketID(id string) string {
	if id == "" || strings.HasPrefix(id, "<") {
		return id
	}
	return "<" + id + ">"
}

// partSize counts bytes of a part without buffering it in memory.
func partSize(r io.Reader) (bool, int64) {
	n, err := io.Copy(io.Discard, r)
	return err == nil, n
}

// htmlToText is a deliberately small fallback: strip tags and collapse
// whitespace so that the CLI always has something readable to show.
func htmlToText(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	fields := strings.Fields(b.String())
	return strings.Join(fields, " ")
}
