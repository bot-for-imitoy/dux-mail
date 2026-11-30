package cli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	app "duxmail/internal/config"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
	"duxmail/internal/testmail"
)

// Source identifies where a CLI invocation gets its mail from.
type Source string

const (
	// SourceEnv uses a real account configured through DUXMAIL_* variables or
	// config.toml, connected directly by this process.
	SourceEnv Source = "env"
	// SourceDaemon routes requests through the running dmail daemon over its
	// Unix socket.
	SourceDaemon Source = "daemon"
	// SourceDemo uses the in-process fake IMAP server. No network, no
	// credentials, fully deterministic: this is the path CI and `dmail
	// selftest` exercise.
	SourceDemo Source = "demo"
)

// Notices explains, in operator-facing terms, how a session was established.
const (
	noticeDemo        = "using the built-in fake IMAP server (no network, no credentials)"
	noticeDaemon      = "connected through the dmail daemon"
	noticeDirect      = "daemon not running; connected directly (start one with `dmail daemon`)"
	noticeDirectNoKey = "daemon not running; direct connection uses the same credentials"
)

// Session is an open mail session plus its provenance, so that output can
// state clearly whether it came from real mail, the daemon, or the fake server.
type Session struct {
	// Client is set for direct and demo sessions.
	Client *mail.Client
	// IPC is set for daemon-backed sessions.
	IPC     *ipc.Client
	Account *app.Account
	Source  Source
	Notices []string

	closers []func()
}

// Close releases the session resources.
func (s *Session) Close() {
	for i := len(s.closers) - 1; i >= 0; i-- {
		s.closers[i]()
	}
}

// List returns recent messages from either the daemon or a direct connection.
func (s *Session) List(opts mail.ListOptions) (*mail.ListResult, error) {
	if s.IPC != nil {
		var res mail.ListResult
		_, err := s.IPC.Call(ipc.MethodList, ipc.ListParams{
			Mailbox: opts.Mailbox,
			Limit:   opts.Limit,
			Unseen:  opts.Unseen,
		}, &res)
		if err != nil {
			return nil, err
		}
		return &res, nil
	}
	return s.Client.List(opts)
}

// FetchMessage returns one parsed message.
func (s *Session) FetchMessage(mailbox string, uid uint32) (*mail.Message, error) {
	if s.IPC != nil {
		var msg mail.Message
		if _, err := s.IPC.Call(ipc.MethodMessage, ipc.MessageParams{
			Mailbox: mailbox,
			UID:     uid,
		}, &msg); err != nil {
			return nil, err
		}
		return &msg, nil
	}
	return s.Client.FetchMessage(mailbox, uid)
}

// Mailboxes returns the mailbox names.
func (s *Session) Mailboxes() ([]string, error) {
	if s.IPC != nil {
		var out struct {
			Mailboxes []string `json:"mailboxes"`
		}
		if _, err := s.IPC.Call(ipc.MethodMailboxes, ipc.MailboxesParams{}, &out); err != nil {
			return nil, err
		}
		return out.Mailboxes, nil
	}
	return s.Client.Mailboxes()
}

// Status queries the daemon, if this session uses one.
func (s *Session) Status() (*ipc.StatusData, error) {
	if s.IPC == nil {
		return nil, errors.New("session is not daemon-backed")
	}
	var st ipc.StatusData
	if _, err := s.IPC.Call(ipc.MethodStatus, nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// OpenDemo starts the in-process fake IMAP server and connects to it.
func OpenDemo() (*Session, error) {
	srv, err := testmail.Start()
	if err != nil {
		return nil, err
	}
	if err := srv.Seed(); err != nil {
		srv.Close()
		return nil, err
	}
	host, port, err := net.SplitHostPort(srv.Addr)
	if err != nil {
		srv.Close()
		return nil, fmt.Errorf("demo: split address %q: %w", srv.Addr, err)
	}
	acc := &app.Account{
		Name:         srv.User,
		Email:        srv.User,
		Password:     srv.Pass,
		IMAPHost:     host,
		IMAPPort:     atoiSafe(port),
		IMAPSecurity: app.SecurityNone,
	}
	cl, err := mail.Dial(acc)
	if err != nil {
		srv.Close()
		return nil, fmt.Errorf("demo: %w", err)
	}
	s := &Session{
		Client:  cl,
		Account: acc,
		Source:  SourceDemo,
		Notices: []string{noticeDemo},
	}
	s.closers = append(s.closers, func() { cl.Close() }, func() { srv.Close() })
	return s, nil
}

// atoiSafe parses a decimal port, returning 0 on malformed input.
func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// CredentialsPresent reports whether a usable account is configured, either in
// the config file or through the environment.
func CredentialsPresent() bool {
	res, err := app.NewResolver()
	if err != nil {
		return false
	}
	if _, err := res.Resolve(""); err == nil {
		return true
	}
	acc, err := app.LoadFromEnv()
	return err == nil && acc != nil
}

// DaemonSocket returns the socket path, or "" when it cannot be derived.
func DaemonSocket() string {
	p, err := ipc.SocketPathFor()
	if err != nil {
		return ""
	}
	return p
}

// OpenDaemon connects to a running daemon.
//
// It returns ipc.ErrDaemonUnavailable when nothing is listening, which callers
// treat as "fall back to a direct connection" rather than an error.
func OpenDaemon() (*Session, error) { return openDaemonAt(DaemonSocket()) }

// openDaemonAt connects to a daemon at an explicit socket path.
func openDaemonAt(path string) (*Session, error) {
	if path == "" {
		return nil, ipc.ErrDaemonUnavailable
	}
	c := ipc.NewClient(path)
	if err := c.Ping(); err != nil {
		if errors.Is(err, ipc.ErrDaemonUnavailable) {
			return nil, ipc.ErrDaemonUnavailable
		}
		// A structured error from a live daemon is still a live daemon; only
		// transport problems mean "not running".
		var remote *ipc.RemoteError
		if errors.As(err, &remote) {
			return &Session{IPC: c, Source: SourceDaemon, Notices: []string{noticeDaemon}}, nil
		}
		return nil, ipc.ErrDaemonUnavailable
	}
	return &Session{IPC: c, Source: SourceDaemon, Notices: []string{noticeDaemon}}, nil
}

// OpenDirect connects straight to the configured account, bypassing the daemon.
func OpenDirect() (*Session, error) {
	res, err := app.NewResolver()
	if err != nil {
		return nil, err
	}
	acc, err := res.Resolve("")
	if err != nil {
		return nil, err
	}
	cl, err := mail.Dial(acc)
	if err != nil {
		return nil, err
	}
	return &Session{
		Client:  cl,
		Account: acc,
		Source:  SourceEnv,
		closers: []func(){func() { cl.Close() }},
	}, nil
}

// OpenEnv is kept for callers that explicitly want a direct connection.
func OpenEnv() (*Session, error) { return OpenDirect() }

// PrintNotices writes session provenance to w as comment lines.
func (s *Session) PrintNotices(w io.Writer) {
	for _, n := range s.Notices {
		fmt.Fprintf(w, "# %s\n", n)
	}
}

// daemonWarning returns the credential warning carried by a daemon status, or
// "" when the daemon is using the keyring.
func daemonWarning(st *ipc.StatusData) string {
	if st == nil || st.CredentialSecure {
		return ""
	}
	if st.CredentialWarning == "" {
		return "daemon is using an unencrypted credential store"
	}
	return st.CredentialWarning
}

// errHint joins an error with its hint on one line.
func errHint(err error) string {
	var remote *ipc.RemoteError
	if errors.As(err, &remote) && remote.Hint != "" {
		return fmt.Sprintf("%s (%s)", remote.Message, remote.Hint)
	}
	return oneLine(err.Error())
}

var _ = strings.TrimSpace
