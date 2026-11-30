package mail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"

	gomsg "github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
)

// parseBack decodes a rendered message the way a receiving client would.
//
// It deliberately uses go-message (an independent implementation from the
// go-mail writer under test), so a self-consistent encoding bug cannot hide.
func parseBack(t *testing.T, raw []byte) *gomail.Reader {
	t.Helper()
	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil && !gomsg.IsUnknownCharset(err) {
		t.Fatalf("parse rendered message: %v", err)
	}
	if mr == nil {
		t.Fatal("no message reader")
	}
	return mr
}

// bodyOf reads the first text part of a parsed message.
func bodyOf(t *testing.T, mr *gomail.Reader) (text string, attachments []string) {
	t.Helper()
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil && !gomsg.IsUnknownCharset(err) {
			break
		}
		if part == nil {
			break
		}
		switch h := part.Header.(type) {
		case *gomail.InlineHeader:
			b, _ := io.ReadAll(part.Body)
			if text == "" {
				text = string(b)
			}
		case *gomail.AttachmentHeader:
			name, _ := h.Filename()
			attachments = append(attachments, name)
			_, _ = io.Copy(io.Discard, part.Body)
		}
	}
	return text, attachments
}

func TestRenderMIMERoundTrips(t *testing.T) {
	dir := t.TempDir()
	attPath := dir + "/report.pdf"
	if err := writeFileForTest(attPath, []byte("%PDF-1.4 fake attachment payload")); err != nil {
		t.Fatal(err)
	}

	out := &Outgoing{
		From:     "bot@example.test",
		FromName: "测试发件人",
		To:       []string{"bot@example.test"},
		Subject:  "[dmail test] 中文主题与附件",
		Body:     "这是一封测试邮件的正文。\nSecond line in ASCII.",
		Attachments: []OutgoingAttachment{
			{Path: attPath, Name: "报表.pdf"},
		},
	}

	raw, err := RenderMIME(out)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("rendered message is empty")
	}
	if !bytes.Contains(raw, []byte("Message-ID:")) &&
		!bytes.Contains(raw, []byte("message-id:")) {
		t.Log("note: no Message-ID header; the server will add one")
	}

	mr := parseBack(t, raw)
	defer mr.Close()

	// Headers must be RFC 2047-encoded and therefore decode losslessly.
	subject, err := mr.Header.Subject()
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if subject != out.Subject {
		t.Errorf("subject = %q, want %q", subject, out.Subject)
	}

	from, err := mr.Header.AddressList("From")
	if err != nil {
		t.Fatalf("decode from: %v", err)
	}
	if len(from) != 1 || from[0].Address != "bot@example.test" {
		t.Errorf("from = %+v", from)
	}
	if from[0].Name != "测试发件人" {
		t.Errorf("from name = %q, want 测试发件人", from[0].Name)
	}

	to, err := mr.Header.AddressList("To")
	if err != nil {
		t.Fatalf("decode to: %v", err)
	}
	if len(to) != 1 || to[0].Address != "bot@example.test" {
		t.Errorf("to = %+v", to)
	}

	// Body and attachment names must survive the transfer encoding.
	text, attachments := bodyOf(t, mr)
	if !strings.Contains(text, "这是一封测试邮件的正文") {
		t.Errorf("body lost its UTF-8 content: %q", text)
	}
	if !strings.Contains(text, "Second line in ASCII.") {
		t.Errorf("body lost its ASCII line: %q", text)
	}
	if len(attachments) != 1 {
		t.Fatalf("attachments = %v, want one", attachments)
	}
	if attachments[0] != "报表.pdf" {
		t.Errorf("attachment name = %q, want 报表.pdf", attachments[0])
	}
}

func TestRenderMIMEHeadersAreEncoded(t *testing.T) {
	out := &Outgoing{
		From:     "bot@example.test",
		FromName: "张三",
		To:       []string{"bot@example.test"},
		Subject:  "中文主题",
		Body:     "body",
	}
	raw, err := RenderMIME(out)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	// A raw UTF-8 subject would be a protocol violation; RFC 2047 requires
	// encoded-words for non-ASCII header text.
	headerBlock := string(raw)
	if idx := strings.Index(headerBlock, "\r\n\r\n"); idx >= 0 {
		headerBlock = headerBlock[:idx]
	}
	if strings.Contains(headerBlock, "中文主题") {
		t.Errorf("subject was written as raw UTF-8 instead of an encoded-word:\n%s", headerBlock)
	}
	if !strings.Contains(headerBlock, "=?") {
		t.Errorf("expected an RFC 2047 encoded-word in the headers:\n%s", headerBlock)
	}
}

func TestRenderMIMEAttachmentIsBase64(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("binary-ish payload "), 60)
	attPath := dir + "/data.bin"
	if err := writeFileForTest(attPath, payload); err != nil {
		t.Fatal(err)
	}

	raw, err := RenderMIME(&Outgoing{
		From:        "bot@example.test",
		To:          []string{"bot@example.test"},
		Subject:     "attachment encoding",
		Body:        "see attached",
		Attachments: []OutgoingAttachment{{Path: attPath}},
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	if !bytes.Contains(raw, []byte("Content-Transfer-Encoding: base64")) {
		t.Errorf("attachment part is not base64 encoded:\n%s", firstLines(raw, 40))
	}

	// Extract the base64 block and confirm it decodes to the original bytes.
	mr := parseBack(t, raw)
	defer mr.Close()
	var decoded []byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF || part == nil {
			break
		}
		if err != nil && !gomsg.IsUnknownCharset(err) {
			break
		}
		if _, ok := part.Header.(*gomail.AttachmentHeader); ok {
			decoded, _ = io.ReadAll(part.Body)
			break
		}
	}
	if !bytes.Equal(decoded, payload) {
		t.Errorf("attachment did not round-trip: got %d bytes, want %d", len(decoded), len(payload))
	}
}

func TestRenderMIMELongLinesAreWrapped(t *testing.T) {
	// A long ASCII line must be quoted-printable wrapped so it stays under the
	// 998-octet SMTP limit.
	long := strings.Repeat("abcdefghij", 200) // 2000 bytes
	raw, err := RenderMIME(&Outgoing{
		From:    "bot@example.test",
		To:      []string{"bot@example.test"},
		Subject: "long line",
		Body:    long,
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for i, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Errorf("line %d is %d bytes, exceeds the 998-octet SMTP limit", i+1, len(line))
		}
	}
}

// Helpers shared by the smtp tests.

func writeFileForTest(path string, data []byte) error {
	return writeFileMode(path, data)
}

func firstLines(b []byte, n int) string {
	lines := strings.Split(string(b), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// decodeB64 is used by tests that inspect a specific part.
func decodeB64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimSpace(s))
}

var _ = quotedprintable.NewReader
var _ = mime.TypeByExtension
var _ = mail.ParseAddress
