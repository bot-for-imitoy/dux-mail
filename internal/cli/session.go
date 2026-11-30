package cli

import (
	"fmt"
	"io"
	"net"

	app "duxmail/internal/config"
	"duxmail/internal/mail"
	"duxmail/internal/testmail"
)

// Source identifies where a CLI invocation gets its mail from.
type Source string

const (
	// SourceEnv uses a real account configured through DUXMAIL_* variables.
	SourceEnv Source = "env"
	// SourceDemo uses the in-process fake IMAP server. No network, no
	// credentials, fully deterministic: this is the path CI and `dmail
	// selftest` exercise.
	SourceDemo Source = "demo"
)

// Session is an open mail session plus its provenance, so that output can
// state clearly whether it came from real mail or from the fake server.
type Session struct {
	Client  *mail.Client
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
		Notices: []string{
			"using the built-in fake IMAP server (no network, no credentials)",
		},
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

// CredentialsPresent reports whether a real account is configured.
func CredentialsPresent() bool {
	acc, err := app.LoadFromEnv()
	return err == nil && acc != nil
}

// OpenEnv connects to the account described by the environment.
//
// The returned error is already redacted and carries the provider hint when
// the server refused authentication.
func OpenEnv() (*Session, error) {
	acc, err := app.LoadFromEnv()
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

// PrintNotices writes session provenance to w as indented comment lines.
func (s *Session) PrintNotices(w io.Writer) {
	for _, n := range s.Notices {
		fmt.Fprintf(w, "# %s\n", n)
	}
}
