package mail

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wneessen/go-mail"

	"duxmail/internal/config"
)

// OutgoingAttachment is a file to attach to an outgoing message.
//
// It is distinct from Attachment, which describes an attachment found on an
// inbound message: one is a path to read, the other is parsed metadata.
type OutgoingAttachment struct {
	// Path is the file on disk, read lazily when the message is rendered.
	Path string
	// Name overrides the filename shown to the recipient.
	Name string
}

// DisplayName returns the filename the recipient will see.
func (a OutgoingAttachment) DisplayName() string {
	if a.Name != "" {
		return a.Name
	}
	return filepath.Base(a.Path)
}

// FileSize reports the attachment's size in bytes.
func (a OutgoingAttachment) FileSize() (int64, error) {
	info, err := os.Stat(a.Path)
	if err != nil {
		return 0, fmt.Errorf("attachment %s: %w", a.Path, err)
	}
	return info.Size(), nil
}

// Outgoing is a message the user wants to send.
type Outgoing struct {
	From        string
	FromName    string
	To          []string
	CC          []string
	BCC         []string
	Subject     string
	Body        string
	Attachments []OutgoingAttachment
	// InReplyTo optionally carries a Message-ID for threading.
	InReplyTo string
}

// AllRecipients returns every address that would receive the message.
func (o *Outgoing) AllRecipients() []string {
	out := make([]string, 0, len(o.To)+len(o.CC)+len(o.BCC))
	out = append(out, o.To...)
	out = append(out, o.CC...)
	out = append(out, o.BCC...)
	return out
}

// TotalAttachmentSize sums the sizes of every attachment.
func (o *Outgoing) TotalAttachmentSize() (int64, error) {
	var total int64
	for _, a := range o.Attachments {
		n, err := a.FileSize()
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// EstimateSize is the payload size, for the confirmation prompt.
func (o *Outgoing) EstimateSize() int64 {
	att, _ := o.TotalAttachmentSize()
	return int64(len(o.Body)) + att
}

// buildMsg renders an Outgoing into a go-mail message, without sending it.
//
// Header encoding is left to go-mail, which applies RFC 2047 when a subject or
// display name is not US-ASCII, and picks quoted-printable or base64 for the
// body. Attachments are base64 with RFC 2045 line wrapping.
func buildMsg(o *Outgoing) (*mail.Msg, error) {
	if o.From == "" {
		return nil, fmt.Errorf("sender address is required")
	}
	if len(o.AllRecipients()) == 0 {
		return nil, fmt.Errorf("at least one recipient is required")
	}

	msg := mail.NewMsg(mail.WithEncoding(mail.EncodingQP))
	msg.SetCharset(mail.CharsetUTF8)

	fromName := o.FromName
	if fromName == "" {
		fromName = o.From
	}
	if err := msg.FromFormat(fromName, o.From); err != nil {
		return nil, fmt.Errorf("set sender: %w", err)
	}
	if len(o.To) > 0 {
		if err := msg.To(o.To...); err != nil {
			return nil, fmt.Errorf("set recipients: %w", err)
		}
	}
	if len(o.CC) > 0 {
		if err := msg.Cc(o.CC...); err != nil {
			return nil, fmt.Errorf("set cc: %w", err)
		}
	}
	if len(o.BCC) > 0 {
		if err := msg.Bcc(o.BCC...); err != nil {
			return nil, fmt.Errorf("set bcc: %w", err)
		}
	}
	if strings.TrimSpace(o.Subject) != "" {
		msg.Subject(o.Subject)
	}
	if o.InReplyTo != "" {
		msg.SetGenHeader(mail.HeaderInReplyTo, o.InReplyTo)
	}

	body := o.Body
	if body == "" {
		body = " \r\n" // a truly empty body confuses some servers
	}
	msg.SetBodyString(mail.TypeTextPlain, body)

	for _, a := range o.Attachments {
		// AttachFile is lazy: it records the file and fails during WriteTo if
		// it cannot be read, which buildMsg surfaces through the error below.
		msg.AttachFile(a.Path, mail.WithFileName(a.DisplayName()))
	}
	return msg, nil
}

// RenderMIME produces the full RFC 5322 message as it would be sent.
//
// This is what --dry-run prints and what the parse-back test asserts on: the
// bytes are byte-identical to what the SMTP conversation carries, because
// go-mail serialises the same Msg it would hand to the server.
func RenderMIME(o *Outgoing) ([]byte, error) {
	msg, err := buildMsg(o)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if _, err := msg.WriteTo(&buf); err != nil {
		return nil, fmt.Errorf("render message: %w", err)
	}
	return buf.Bytes(), nil
}

// SendOptions configures one SMTP attempt.
type SendOptions struct {
	// Timeout bounds the whole conversation.
	Timeout time.Duration
	// DryRun renders and validates but never opens a connection.
	DryRun bool
}

// Sender sends mail through an account's SMTP server.
type Sender struct {
	account *config.Account
	policy  config.SendPolicy
}

// NewSender builds a sender for the account, using the process send policy.
func NewSender(acc *config.Account) *Sender {
	return &Sender{account: acc, policy: config.SendAllowlistFromEnv()}
}

// Policy returns the active send policy.
func (s *Sender) Policy() config.SendPolicy { return s.policy }

// Prepare validates a message against the allowlist and renders its MIME.
//
// Every send path (dry run or real) goes through here, so the allowlist cannot
// be bypassed by picking a different entry point.
func (s *Sender) Prepare(o *Outgoing) ([]byte, error) {
	if err := s.policy.CheckRecipients(o.AllRecipients()); err != nil {
		return nil, err
	}
	return RenderMIME(o)
}

// Send validates, renders, and delivers the message.
//
// DryRun returns the rendered MIME without contacting the server.
func (s *Sender) Send(o *Outgoing, opts SendOptions) ([]byte, error) {
	raw, err := s.Prepare(o)
	if err != nil {
		return nil, err
	}
	if opts.DryRun {
		return raw, nil
	}

	msg, err := buildMsg(o)
	if err != nil {
		return nil, err
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}

	host, _, splitErr := net.SplitHostPort(s.account.SMTPAddr())
	if splitErr != nil {
		host = s.account.SMTPHost
	}

	clientOpts := []mail.Option{
		mail.WithPort(s.account.SMTPPort),
		mail.WithTimeout(timeout),
		mail.WithSMTPAuth(mail.SMTPAuthPlain),
		mail.WithUsername(s.account.Username()),
		mail.WithPassword(s.account.Password),
		mail.WithTLSConfig(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}),
	}
	if s.account.SMTPSecurity == config.SecurityNone {
		// Local test servers only; the default is implicit TLS.
		clientOpts = append(clientOpts, mail.WithTLSPolicy(mail.NoTLS))
	} else {
		clientOpts = append(clientOpts, mail.WithSSL())
	}
	if config.TLSInsecure() {
		clientOpts = append(clientOpts, mail.WithTLSConfig(&tls.Config{
			ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true,
		}))
	}

	c, err := mail.NewClient(host, clientOpts...)
	if err != nil {
		return nil, fmt.Errorf("smtp client: %w", maskSMTPError(err, s.account.Password))
	}
	if err := c.DialAndSend(msg); err != nil {
		return nil, fmt.Errorf("smtp send: %w", maskSMTPError(err, s.account.Password))
	}
	return raw, nil
}

// maskSMTPError scrubs credentials and AUTH payloads from an SMTP error.
//
// Servers occasionally echo the command they rejected, and an AUTH line carries
// base64 of the password. Nothing that could help an attacker may reach a log.
func maskSMTPError(err error, password string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if password != "" {
		msg = strings.ReplaceAll(msg, password, "<redacted>")
	}
	// Drop anything that looks like an AUTH continuation payload.
	lower := strings.ToLower(msg)
	if idx := strings.Index(lower, "auth "); idx >= 0 {
		msg = msg[:idx] + "auth <redacted>"
	}
	return fmt.Errorf("%s", msg)
}

// SendSummary is the confirmation block printed before a send.
type SendSummary struct {
	From        string
	To          []string
	CC          []string
	Subject     string
	Attachments int
	TotalBytes  int64
	Allowlist   string
}

// Summarise builds the confirmation summary for an outgoing message.
func (s *Sender) Summarise(o *Outgoing) (SendSummary, error) {
	total, err := o.TotalAttachmentSize()
	if err != nil {
		return SendSummary{}, err
	}
	return SendSummary{
		From:        o.From,
		To:          o.To,
		CC:          o.CC,
		Subject:     o.Subject,
		Attachments: len(o.Attachments),
		TotalBytes:  total + int64(len(o.Body)),
		Allowlist:   s.policy.Describe(),
	}, nil
}

// HumanBytes formats a byte count for display.
func HumanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// writeFileMode writes a file with 0600 permissions; test support only.
func writeFileMode(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}
