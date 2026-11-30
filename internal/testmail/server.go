// Package testmail provides an in-process fake IMAP server used for
// integration tests and for `dmail selftest`.
//
// It exists so that the whole chain (dial -> LOGIN -> SELECT -> FETCH ->
// MIME parse) can be exercised without a real mailbox or credentials. The
// server listens on a loopback port and speaks plain IMAP; callers must set
// the account security mode to "none".
package testmail

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// Sample message identifiers used by Seed.
const (
	SampleUser = "bot@example.test"
	SamplePass = "self-test-password"
)

// Server is a running fake IMAP server.
type Server struct {
	Addr   string
	User   string
	Pass   string
	Secure bool // true when the listener speaks implicit TLS

	ln   net.Listener
	srv  *imapserver.Server
	mem  *imapmemserver.Server
	user *imapmemserver.User

	mu     sync.Mutex
	closed bool

	// faults lets a test inject a server-side failure at one command, which is
	// how the "delete the old copy failed" recovery path becomes observable.
	faults *faults
}

// faults holds the injectable failures, shared with every session.
type faults struct {
	mu          sync.Mutex
	failExpunge bool
}

// FailExpunge makes every EXPUNGE/UID EXPUNGE fail until turned off.
func (s *Server) FailExpunge(on bool) {
	if s.faults == nil {
		return
	}
	s.faults.mu.Lock()
	s.faults.failExpunge = on
	s.faults.mu.Unlock()
}

func (f *faults) expungeFailing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failExpunge
}

// faultSession wraps the in-memory session so a test can break one command.
type faultSession struct {
	imapserver.Session
	faults *faults
}

func (s *faultSession) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	if s.faults.expungeFailing() {
		return fmt.Errorf("testmail: injected EXPUNGE failure")
	}
	return s.Session.Expunge(w, uids)
}

// Start launches a fake IMAP server on a random loopback port, plaintext.
func Start() (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("testmail: listen: %w", err)
	}
	return start(ln, false)
}

// StartAt launches a plaintext fake IMAP server on a specific address.
//
// An empty addr means "random loopback port", same as Start. The address must
// be a loopback address: this server has no authentication protections.
func StartAt(addr string) (*Server, error) {
	if addr == "" {
		return Start()
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("testmail: listen %s: %w", addr, err)
	}
	return start(ln, false)
}

// StartTLS launches a fake IMAP server with implicit TLS (IMAPS), using a
// throwaway self-signed certificate. Clients must disable verification for
// this connection; the server never leaves 127.0.0.1.
func StartTLS() (*Server, error) {
	cert, err := selfSignedCert()
	if err != nil {
		return nil, err
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		return nil, fmt.Errorf("testmail: listen tls: %w", err)
	}
	return start(ln, true)
}

// StartWithoutUIDPlus launches a fake server that does not advertise UIDPLUS,
// which is how a client discovers that APPEND cannot report the new UID and
// must fall back to Message-ID reconciliation.
func StartWithoutUIDPlus() (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("testmail: listen: %w", err)
	}
	return startWith(ln, false, false)
}

func start(ln net.Listener, secure bool) (*Server, error) {
	return startWith(ln, secure, true)
}

func startWith(ln net.Listener, secure, uidPlus bool) (*Server, error) {

	mem := imapmemserver.New()
	u := imapmemserver.NewUser(SampleUser, SamplePass)

	// Standard mailboxes, mirroring a real provider's folder layout.
	boxes := []struct {
		name  string
		attrs []imap.MailboxAttr
	}{
		{"INBOX", nil},
		{"Sent", []imap.MailboxAttr{imap.MailboxAttrSent}},
		{"Drafts", []imap.MailboxAttr{imap.MailboxAttrDrafts}},
		{"Trash", []imap.MailboxAttr{imap.MailboxAttrTrash}},
	}
	for _, b := range boxes {
		opts := &imap.CreateOptions{}
		if len(b.attrs) > 0 {
			opts.SpecialUse = b.attrs
		}
		if err := u.Create(b.name, opts); err != nil {
			ln.Close()
			return nil, fmt.Errorf("testmail: create %s: %w", b.name, err)
		}
	}
	mem.AddUser(u)

	f := &faults{}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return &faultSession{Session: mem.NewSession(), faults: f}, nil, nil
		},
		// Plaintext loopback only: this server never leaves 127.0.0.1.
		InsecureAuth: true,
		Caps: func() imap.CapSet {
			caps := imap.CapSet{
				imap.CapIMAP4rev1:    {},
				imap.CapIdle:         {},
				imap.CapLiteralMinus: {},
			}
			if uidPlus {
				caps[imap.CapUIDPlus] = struct{}{}
			}
			return caps
		}(),
		Logger: discardLogger{},
	})
	go func() { _ = srv.Serve(ln) }()

	return &Server{
		Addr:   ln.Addr().String(),
		User:   SampleUser,
		Pass:   SamplePass,
		Secure: secure,
		ln:     ln,
		srv:    srv,
		mem:    mem,
		user:   u,
		faults: f,
	}, nil
}

// Close stops the server and closes the listener.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.srv.Close()
	return s.ln.Close()
}

// Seed appends the built-in sample messages to INBOX.
//
// The set deliberately covers the cases the client must survive: UTF-8
// encoded headers, a plain-text body, an HTML-only body, an attachment, an
// already-read message, and an older message that must sort last.
func (s *Server) Seed() error {
	for _, raw := range samples() {
		if _, err := s.user.Append("INBOX", bytes.NewReader(raw), &imap.AppendOptions{}); err != nil {
			return fmt.Errorf("testmail: seed INBOX: %w", err)
		}
	}
	return nil
}

// AppendRaw adds one raw RFC 5322 message to a mailbox.
func (s *Server) AppendRaw(mailbox, raw string) error {
	_, err := s.user.Append(mailbox, strings.NewReader(raw), &imap.AppendOptions{})
	return err
}

func samples() [][]byte {
	msgs := []string{
		// 1: plain text, UTF-8 subject/sender, unread.
		join(
			"From: =?UTF-8?B?5byg5LiJ?= <zhangsan@example.test>",
			"To: bot@example.test",
			"Subject: =?UTF-8?B?5rWL6K+V6YKu5Lu25LiA?=", // 测试邮件一
			"Date: Sun, 30 Nov 2025 09:15:00 +0800",
			"Message-ID: <sample-1@example.test>",
			"MIME-Version: 1.0",
			"Content-Type: text/plain; charset=utf-8",
			"",
			"第一封测试邮件的正文。",
			"This line is ASCII so the plain-text path is covered too.",
			"",
		),
		// 2: attachment present, unread.
		join(
			"From: =?UTF-8?B?5p2O5Zub?= <lisi@example.test>", // 李四
			"To: bot@example.test",
			"Subject: =?UTF-8?B?5bim6ZmE5Lu255qE6YKu5Lu2?=", // 带附件的邮件
			"Date: Sun, 30 Nov 2025 10:45:00 +0800",
			"Message-ID: <sample-2@example.test>",
			"MIME-Version: 1.0",
			`Content-Type: multipart/mixed; boundary="mix-boundary"`,
			"",
			"--mix-boundary",
			"Content-Type: text/plain; charset=utf-8",
			"",
			"附件说明：请查收报表。",
			"--mix-boundary",
			"Content-Type: application/pdf",
			`Content-Disposition: attachment; filename="report.pdf"`,
			"Content-Transfer-Encoding: base64",
			"",
			"JVBERi0xLjQKJcOkw7zDtsOfCg==",
			"--mix-boundary--",
			"",
		),
		// 3: HTML only, unread; exercises the html->text fallback.
		join(
			"From: =?UTF-8?B?546L5LqU?= <wangwu@example.test>", // 王五
			"To: bot@example.test",
			"Subject: HTML only message",
			"Date: Sun, 30 Nov 2025 11:05:00 +0800",
			"Message-ID: <sample-3@example.test>",
			"MIME-Version: 1.0",
			"Content-Type: text/html; charset=utf-8",
			"",
			"<html><body><p>Hello <b>HTML</b> world.</p></body></html>",
			"",
		),
		// 4: oldest message; must sort last.
		join(
			"From: bot@example.test",
			"To: bot@example.test",
			"Subject: =?UTF-8?B?5pyA5pen55qE5LiA5bCB?=", // 最旧的一封
			"Date: Fri, 21 Nov 2025 08:00:00 +0800",
			"Message-ID: <sample-4@example.test>",
			"MIME-Version: 1.0",
			"Content-Type: text/plain; charset=utf-8",
			"",
			"Older message body.",
			"",
		),
	}
	out := make([][]byte, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, []byte(m))
	}
	return out
}

func join(lines ...string) string { return strings.Join(lines, "\r\n") }

// discardLogger silences the server's internal logging. imapserver.Logger only
// requires Printf; the wider method set below keeps the type useful if the
// interface grows.
type discardLogger struct{}

func (discardLogger) Printf(format string, v ...any) {}

// WaitReady polls until the server accepts a TCP connection or times out.
func (s *Server) WaitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", s.Addr, 200*time.Millisecond)
		if err == nil {
			c.Close()
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("testmail: server did not become ready")
}

// selfSignedCert builds a throwaway certificate for the loopback listener.
func selfSignedCert() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("testmail: generate key: %w", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "dux-mail test server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("testmail: create certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// WriteFixture writes a config.toml and a 0600 credentials file into dir,
// pointing at this server. Used by the standalone testdata/fakeimap tool so a
// real daemon binary can be driven against it.
//
// The files are created with restrictive permissions: the credentials file is
// 0600 and the directory 0700.
func (s *Server) WriteFixture(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("testmail: create fixture dir: %w", err)
	}
	host, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("testmail: split address: %w", err)
	}

	cfg := fmt.Sprintf(`# Generated by testdata/fakeimap — a throwaway local test fixture.
# The account below is a fake server on loopback; it holds no real secret.
[general]
default_account = %q
poll_interval = 3600

[[accounts]]
name = "fixture"
email = %q
imap_host = %q
imap_port = %s
imap_security = "none"
smtp_host = %q
smtp_port = %s
smtp_security = "none"
`, s.User, s.User, host, port, host, port)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(cfg), 0o600); err != nil {
		return fmt.Errorf("testmail: write config: %w", err)
	}

	creds := "# Generated by testdata/fakeimap — fake server, fake password.\n" +
		s.User + " = " + s.Pass + "\n"
	credPath := filepath.Join(dir, "credentials")
	if err := os.WriteFile(credPath, []byte(creds), 0o600); err != nil {
		return fmt.Errorf("testmail: write credentials: %w", err)
	}
	if err := os.Chmod(credPath, 0o600); err != nil {
		return fmt.Errorf("testmail: chmod credentials: %w", err)
	}
	return nil
}
