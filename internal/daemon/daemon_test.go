package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"duxmail/internal/config"
	"duxmail/internal/ipc"
	"duxmail/internal/testmail"
)

// fixture is a daemon wired to a fake IMAP server, with everything on
// loopback and in a temp directory.
type fixture struct {
	Daemon *Daemon
	Server *ipc.Server
	Client *ipc.Client
	Sock   string
	Dir    string
	Mail   *testmail.Server
}

// newFixture builds the daemon and its fake upstream.
func newFixture(t *testing.T, tweak func(*config.Config)) *fixture {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	// Neutralise anything the ambient shell may have exported.
	for _, k := range []string{"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD"} {
		t.Setenv(k, "")
	}
	_ = os.Unsetenv("DUXMAIL_EMAIL")
	_ = os.Unsetenv("DUXMAIL_PASSWORD")

	mailSrv, err := testmail.Start()
	if err != nil {
		t.Fatalf("fake mail server: %v", err)
	}
	t.Cleanup(func() { mailSrv.Close() })
	if err := mailSrv.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}

	host, portText, err := net.SplitHostPort(mailSrv.Addr)
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port := 0
	for _, r := range portText {
		port = port*10 + int(r-'0')
	}

	cfgDir := filepath.Join(dir, "dux-mail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfg := &config.Config{
		General: config.General{DefaultAccount: mailSrv.User, PollInterval: 3600},
		Accounts: []config.Account{{
			Name:         "test",
			Email:        mailSrv.User,
			IMAPHost:     host,
			IMAPPort:     port,
			IMAPSecurity: config.SecurityNone,
			SMTPHost:     host,
			SMTPPort:     port,
			SMTPSecurity: config.SecurityNone,
		}},
	}
	if tweak != nil {
		tweak(cfg)
	}
	cfgPath := filepath.Join(cfgDir, "config.toml")
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	credBody := mailSrv.User + " = " + mailSrv.Pass + "\n"
	credPath := filepath.Join(cfgDir, "credentials")
	if err := os.WriteFile(credPath, []byte(credBody), 0o600); err != nil {
		t.Fatalf("write credentials: %v", err)
	}

	d, err := New(Options{
		ConfigPath:     cfgPath,
		DisablePolling: true,
		Logger:         log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatalf("new daemon: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	sock := filepath.Join(dir, "sock")
	ln, err := ipc.Listen(sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &ipc.Server{SocketPath: sock, Handle: d.Handle, HandleStream: d.HandleStream, Log: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})

	return &fixture{Daemon: d, Server: srv, Client: ipc.NewClient(sock), Sock: sock, Dir: dir, Mail: mailSrv}
}

func TestListOverIPC(t *testing.T) {
	f := newFixture(t, nil)

	var res struct {
		Mailbox  string `json:"mailbox"`
		Total    uint32 `json:"total"`
		Source   string `json:"source"`
		Messages []struct {
			UID     uint32 `json:"uid"`
			Subject string `json:"subject"`
		} `json:"messages"`
	}
	if _, err := f.Client.Call(ipc.MethodList, ipc.ListParams{Limit: 3}, &res); err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Mailbox != "INBOX" {
		t.Errorf("mailbox = %q", res.Mailbox)
	}
	if res.Source != "daemon" {
		t.Errorf("source = %q, want daemon", res.Source)
	}
	if res.Total != 4 {
		t.Errorf("total = %d, want 4", res.Total)
	}
	if len(res.Messages) != 3 {
		t.Errorf("limit ignored: got %d messages", len(res.Messages))
	}
}

func TestMessageOverIPC(t *testing.T) {
	f := newFixture(t, nil)

	var list struct {
		Messages []struct {
			UID            uint32 `json:"uid"`
			HasAttachments bool   `json:"has_attachments"`
		} `json:"messages"`
	}
	if _, err := f.Client.Call(ipc.MethodList, ipc.ListParams{Limit: 5}, &list); err != nil {
		t.Fatalf("list: %v", err)
	}

	var target uint32
	for _, m := range list.Messages {
		if m.HasAttachments {
			target = m.UID
		}
	}
	if target == 0 {
		t.Fatal("no attachment message in the fixture")
	}

	var msg struct {
		Subject string `json:"subject"`
		Text    string `json:"text"`
		Attach  []struct {
			Filename string `json:"filename"`
		} `json:"attachments"`
	}
	if _, err := f.Client.Call(ipc.MethodMessage, ipc.MessageParams{UID: target}, &msg); err != nil {
		t.Fatalf("message: %v", err)
	}
	if msg.Text == "" {
		t.Error("empty body")
	}
	if len(msg.Attach) != 1 || msg.Attach[0].Filename != "report.pdf" {
		t.Errorf("attachments = %+v", msg.Attach)
	}
}

func TestMessageRequiresUID(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.Client.Call(ipc.MethodMessage, ipc.MessageParams{}, nil)
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected a structured error, got %v", err)
	}
	if remote.Code != ipc.CodeBadRequest {
		t.Errorf("code = %q, want %q", remote.Code, ipc.CodeBadRequest)
	}
}

func TestMailboxesOverIPC(t *testing.T) {
	f := newFixture(t, nil)
	var out struct {
		Mailboxes []string `json:"mailboxes"`
	}
	if _, err := f.Client.Call(ipc.MethodMailboxes, nil, &out); err != nil {
		t.Fatalf("mailboxes: %v", err)
	}
	found := map[string]bool{}
	for _, m := range out.Mailboxes {
		found[m] = true
	}
	for _, want := range []string{"INBOX", "Sent", "Drafts", "Trash"} {
		if !found[want] {
			t.Errorf("mailbox %q missing from %v", want, out.Mailboxes)
		}
	}
}

func TestStatusReportsCredentialDowngrade(t *testing.T) {
	f := newFixture(t, nil)

	var st ipc.StatusData
	if _, err := f.Client.Call(ipc.MethodStatus, nil, &st); err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Version != ipc.Version {
		t.Errorf("version = %d", st.Version)
	}
	if st.PID != os.Getpid() {
		t.Errorf("pid = %d, want %d", st.PID, os.Getpid())
	}
	if st.CredentialBackend != "file" {
		t.Errorf("backend = %q, want file", st.CredentialBackend)
	}
	if st.CredentialSecure {
		t.Error("file backend must not be reported secure")
	}
	if st.CredentialWarning == "" {
		t.Fatal("downgraded backend must carry a warning")
	}
	if !strings.Contains(st.CredentialWarning, "NOT in the keyring") {
		t.Errorf("warning is not explicit: %q", st.CredentialWarning)
	}
	if len(st.Accounts) != 1 {
		t.Errorf("accounts = %d", len(st.Accounts))
	}
	// The account address must be redacted in the status payload.
	if strings.Contains(st.Accounts[0].Email, "@") && !strings.Contains(st.Accounts[0].Email, "***") {
		// "*@example.test" style redaction is also acceptable.
		if !strings.HasPrefix(st.Accounts[0].Email, "*") {
			t.Errorf("account email not redacted: %q", st.Accounts[0].Email)
		}
	}
}

func TestUnknownMethodKeepsConnection(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.Client.Call("nope", nil)
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) || remote.Code != ipc.CodeUnknownMethod {
		t.Fatalf("error = %v", err)
	}
	if err := f.Client.Ping(); err != nil {
		t.Fatalf("connection unusable after an unknown method: %v", err)
	}
}

func TestConcurrentRequests(t *testing.T) {
	f := newFixture(t, nil)

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			limit := 1 + i%4
			var res struct {
				Messages []json.RawMessage `json:"messages"`
			}
			if _, err := f.Client.Call(ipc.MethodList, ipc.ListParams{Limit: limit}, &res); err != nil {
				errs <- err
				return
			}
			if len(res.Messages) > limit {
				errs <- errors.New("limit ignored for a concurrent request")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestShutdownRequest(t *testing.T) {
	f := newFixture(t, nil)
	select {
	case <-f.Daemon.ShutdownRequested():
		t.Fatal("shutdown should not be signalled before the request")
	default:
	}
	if _, err := f.Client.Call(ipc.MethodShutdown, nil); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	select {
	case <-f.Daemon.ShutdownRequested():
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown request was not recorded")
	}
	// Idempotent: a second request must not panic on a closed channel.
	_, _ = f.Client.Call(ipc.MethodShutdown, nil)
}

func TestMissingCredentialsProducerNoSecretLeak(t *testing.T) {
	f := newFixture(t, nil)
	// Remove the credential file so the store has nothing to offer.
	if err := os.Remove(filepath.Join(f.Dir, "dux-mail", "credentials")); err != nil {
		t.Fatal(err)
	}
	// Force a fresh resolve by dropping any cached session.
	f.Daemon.dropSession(f.Mail.User)

	_, err := f.Client.Call(ipc.MethodList, ipc.ListParams{Limit: 1}, nil)
	if err == nil {
		t.Fatal("expected an error without credentials")
	}
	if strings.Contains(err.Error(), f.Mail.Pass) {
		t.Fatalf("error leaked the password: %v", err)
	}
	if strings.Contains(err.Error(), "credentials") && strings.Contains(err.Error(), "=") {
		t.Errorf("error may contain credential-file contents: %v", err)
	}
}

func TestAuthFailureIsCoded(t *testing.T) {
	f := newFixture(t, nil)
	// Corrupt the stored password so the fake server rejects the login.
	credPath := filepath.Join(f.Dir, "dux-mail", "credentials")
	if err := os.WriteFile(credPath, []byte(f.Mail.User+" = wrong-password-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.Daemon.dropSession(f.Mail.User)

	_, err := f.Client.Call(ipc.MethodList, ipc.ListParams{Limit: 1}, nil)
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected a structured error, got %v", err)
	}
	if remote.Code != ipc.CodeAuthFailed {
		t.Errorf("code = %q, want %q", remote.Code, ipc.CodeAuthFailed)
	}
	if strings.Contains(remote.Message, "wrong-password-value") {
		t.Errorf("error leaked the password: %v", remote.Message)
	}
	if remote.Hint == "" {
		t.Error("auth failures should carry a hint")
	}
}

func TestStartupLogAnnouncesDowngrade(t *testing.T) {
	f := newFixture(t, nil)
	_ = f

	var buf strings.Builder
	logger := log.New(&buf, "", 0)
	d, err := New(Options{
		ConfigPath:     filepath.Join(f.Dir, "dux-mail", "config.toml"),
		DisablePolling: true,
		Logger:         logger,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer d.Close()
	d.LogStartup("/tmp/sock")

	out := buf.String()
	for _, want := range []string{"NOT the system keyring", "WARNING", "unencrypted"} {
		if !strings.Contains(out, want) {
			t.Errorf("startup log missing %q:\n%s", want, out)
		}
	}
}

// TestSendRequiresConfirmation is the daemon-side half of safety rule 3.
func TestSendRequiresConfirmation(t *testing.T) {
	f := newFixture(t, nil)
	// The fixture's account must be on the allowlist, otherwise the request is
	// rejected for the wrong reason (and that is covered separately).
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", f.Mail.User)

	_, err := f.Client.Call(ipc.MethodSend, ipc.SendParams{
		To:      []string{f.Mail.User},
		Subject: "no confirmation",
		Body:    "should not send",
	}, nil)
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected a structured error, got %v", err)
	}
	if remote.Code != ipc.CodeNotConfirmed {
		t.Errorf("code = %q, want %q", remote.Code, ipc.CodeNotConfirmed)
	}
}

// TestSendRejectsOutsideAllowlist is safety rule 1, over IPC.
func TestSendRejectsOutsideAllowlist(t *testing.T) {
	f := newFixture(t, nil)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", f.Mail.User)

	_, err := f.Client.Call(ipc.MethodSend, ipc.SendParams{
		To:        []string{"stranger@example.com"},
		Subject:   "nope",
		Body:      "nope",
		Confirmed: true,
	}, nil)
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected a structured error, got %v", err)
	}
	if remote.Code != ipc.CodeSendForbidden {
		t.Errorf("code = %q, want %q", remote.Code, ipc.CodeSendForbidden)
	}
	if !strings.Contains(remote.Message, "stranger@example.com") {
		t.Errorf("error should name the address: %q", remote.Message)
	}
}

// TestSendDryRunReturnsRenderedMessage checks that dry_run previews without
// delivering, and that the preview really is the message.
func TestSendDryRunReturnsRenderedMessage(t *testing.T) {
	f := newFixture(t, nil)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", f.Mail.User)

	var out ipc.SendData
	if _, err := f.Client.Call(ipc.MethodSend, ipc.SendParams{
		To:      []string{f.Mail.User},
		Subject: "[dmail test] ipc dry run",
		Body:    "正文内容",
		DryRun:  true,
	}, &out); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !out.DryRun {
		t.Error("response should be marked as a dry run")
	}
	if out.Sent {
		t.Error("a dry run must not report the message as sent")
	}
	if out.MessagePreview == "" {
		t.Fatal("dry run should return the rendered message")
	}
	if !strings.Contains(out.MessagePreview, "Subject:") {
		t.Errorf("preview has no headers:\n%s", out.MessagePreview)
	}
	if out.Subject != "[dmail test] ipc dry run" {
		t.Errorf("subject = %q", out.Subject)
	}
	if out.TotalBytes <= 0 {
		t.Errorf("total bytes = %d", out.TotalBytes)
	}
	if !strings.Contains(out.Allowlist, f.Mail.User) {
		t.Errorf("allowlist = %q", out.Allowlist)
	}
}

// TestSendDryRunNeedsNoConfirmation documents the one deliberate asymmetry:
// previewing is allowed without confirmed=true, so a client can inspect the
// message before committing to it.
func TestSendDryRunNeedsNoConfirmation(t *testing.T) {
	f := newFixture(t, nil)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", f.Mail.User)

	var out ipc.SendData
	if _, err := f.Client.Call(ipc.MethodSend, ipc.SendParams{
		To:      []string{f.Mail.User},
		Subject: "preview only",
		Body:    "body",
		DryRun:  true,
	}, &out); err != nil {
		t.Fatalf("dry run without confirmation should be allowed: %v", err)
	}
	if out.Sent {
		t.Error("dry run must never send")
	}
}

// TestSendEmptyRecipientsIsBadRequest covers the parameter validation.
func TestSendEmptyRecipientsIsBadRequest(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.Client.Call(ipc.MethodSend, ipc.SendParams{DryRun: true}, nil)
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected a structured error, got %v", err)
	}
	if remote.Code != ipc.CodeBadRequest {
		t.Errorf("code = %q, want %q", remote.Code, ipc.CodeBadRequest)
	}
}
