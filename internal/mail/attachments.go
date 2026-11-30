package mail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime/quotedprintable"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
)

// AttachmentMeta is what the downloader needs before reading the payload:
// which message it belongs to, what to call it, and how it is encoded.
type AttachmentMeta struct {
	MessageID   string
	Name        string
	ContentType string
	Encoding    string // base64, quoted-printable, 7bit, ...
}

// AttachmentInfo fetches the Message-ID and the MIME header of one part.
//
// Both are tiny compared with the attachment itself, so they are fetched with
// Peek (no \Seen side effect) and buffered; only the payload is streamed.
func (cl *Client) AttachmentInfo(mailbox string, uid uint32, part int) (AttachmentMeta, error) {
	if mailbox == "" {
		mailbox = "INBOX"
	}
	if uid == 0 {
		return AttachmentMeta{}, fmt.Errorf("attachment: uid must be non-zero")
	}
	if part <= 0 {
		return AttachmentMeta{}, fmt.Errorf("attachment: part must be positive")
	}
	if _, err := cl.Select(mailbox); err != nil {
		return AttachmentMeta{}, err
	}

	headerSection := &imap.FetchItemBodySection{
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"Message-Id"},
		Peek:         true,
	}
	mimeSection := &imap.FetchItemBodySection{
		Part:      []int{part},
		Specifier: imap.PartSpecifierMIME,
		Peek:      true,
	}
	bufs, err := cl.c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{
		UID:         true,
		BodySection: []*imap.FetchItemBodySection{headerSection, mimeSection},
	}).Collect()
	if err != nil {
		return AttachmentMeta{}, fmt.Errorf("imap fetch attachment headers uid %d: %w", uid, maskErr(err, cl.account.Password))
	}
	if len(bufs) == 0 || bufs[0] == nil {
		return AttachmentMeta{}, fmt.Errorf("message uid %d not found in %s", uid, mailbox)
	}
	buf := bufs[0]

	meta := AttachmentMeta{}
	if header := buf.FindBodySection(headerSection); len(header) > 0 {
		if ent, err := message.Read(bytes.NewReader(header)); err == nil {
			meta.MessageID = strings.TrimSpace(ent.Header.Get("Message-Id"))
		}
	}
	mimeHeader := buf.FindBodySection(mimeSection)
	if len(mimeHeader) == 0 {
		return AttachmentMeta{}, fmt.Errorf("part %d of uid %d returned no MIME header", part, uid)
	}
	ent, err := message.Read(bytes.NewReader(mimeHeader))
	if err != nil {
		return AttachmentMeta{}, fmt.Errorf("attachment: parse part %d header: %w", part, err)
	}
	meta.ContentType = ent.Header.Get("Content-Type")
	meta.Encoding = strings.ToLower(strings.TrimSpace(ent.Header.Get("Content-Transfer-Encoding")))
	meta.Name = filenameFromHeader(ent.Header)
	if meta.Name == "" {
		meta.Name = fmt.Sprintf("attachment-%d", part)
	}
	return meta, nil
}

// filenameFromHeader extracts a file name from Content-Disposition or
// Content-Type, preferring the RFC 2231 form.
func filenameFromHeader(h message.Header) string {
	if disp, params, err := h.ContentDisposition(); err == nil && disp == "attachment" {
		if name := params["filename"]; name != "" {
			return name
		}
	}
	if _, params, err := h.ContentType(); err == nil {
		if name := params["name"]; name != "" {
			return name
		}
	}
	return ""
}

// StreamAttachment writes the decoded bytes of one part to w.
//
// The raw IMAP literal is transfer-decoded (base64 or quoted-printable) as it
// arrives; nothing is buffered in memory as a whole. progress is called at most
// once per chunk with bytes written so far and the literal's advertised size
// (which may be 0 when the server did not announce one).
func (cl *Client) StreamAttachment(mailbox string, uid uint32, part int, meta AttachmentMeta, w io.Writer, progress func(received, total int64)) error {
	if mailbox == "" {
		mailbox = "INBOX"
	}
	if _, err := cl.Select(mailbox); err != nil {
		return err
	}

	section := &imap.FetchItemBodySection{Part: []int{part}, Peek: true}
	cmd := cl.c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{
		UID:         true,
		BodySection: []*imap.FetchItemBodySection{section},
	})
	defer cmd.Close()

	written := int64(0)
	found := false
	for {
		msg := cmd.Next()
		if msg == nil {
			break
		}
		for {
			item := msg.Next()
			if item == nil {
				break
			}
			body, ok := item.(imapclient.FetchItemDataBodySection)
			if !ok || body.Literal == nil {
				continue
			}
			found = true
			total := body.Literal.Size()
			decoder := transferReader(body.Literal, meta.Encoding)
			buf := make([]byte, 32*1024)
			for {
				n, rerr := decoder.Read(buf)
				if n > 0 {
					if _, werr := w.Write(buf[:n]); werr != nil {
						return werr
					}
					written += int64(n)
					if progress != nil {
						progress(written, total)
					}
				}
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					return fmt.Errorf("attachment: decode part %d: %w", part, rerr)
				}
			}
		}
	}
	if err := cmd.Close(); err != nil {
		return fmt.Errorf("imap fetch attachment uid %d: %w", uid, maskErr(err, cl.account.Password))
	}
	if !found {
		return fmt.Errorf("part %d of uid %d returned no payload", part, uid)
	}
	return nil
}

// transferReader wraps a literal with the right transfer decoder.
func transferReader(r io.Reader, encoding string) io.Reader {
	switch encoding {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	default:
		return r
	}
}
