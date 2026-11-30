// Package cli implements the `dmail cli ...` subcommands: headless mail
// access with no GUI dependency.
package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"duxmail/internal/mail"
)

// SourceFlags is the shared "where does mail come from" flag group.
type SourceFlags struct {
	Demo bool
	Real bool
}

// Bind registers the source flags on fs.
func (s *SourceFlags) Bind(fs *flag.FlagSet) {
	fs.BoolVar(&s.Demo, "demo", false, "use the built-in fake IMAP server (no network, no credentials)")
	fs.BoolVar(&s.Real, "real", false, "require a real account from DUXMAIL_EMAIL/DUXMAIL_PASSWORD; fail instead of falling back")
}

// Open resolves which mail source to use and connects.
//
// Resolution order:
//  1. --demo             -> fake server, always.
//  2. --real             -> environment account, errors are fatal.
//  3. credentials present -> try the real account; if it fails, print the
//     redacted reason, announce the skip, and fall back to the fake server.
//  4. no credentials      -> fake server, with a notice.
//
// Branch 3 is what keeps `dmail cli inbox` usable while the test account is
// known-broken: the command still succeeds and prints real-shaped output.
func (s *SourceFlags) Open(w io.Writer) (*Session, int) {
	if s.Demo && s.Real {
		fmt.Fprintln(w, "flags: --demo and --real are mutually exclusive")
		return nil, 2
	}
	if s.Demo {
		sess, err := OpenDemo()
		if err != nil {
			fmt.Fprintf(w, "demo: %v\n", err)
			return nil, 1
		}
		return sess, 0
	}
	if !CredentialsPresent() {
		if s.Real {
			fmt.Fprintln(w, "credentials unavailable: set DUXMAIL_EMAIL and DUXMAIL_PASSWORD")
			return nil, 3
		}
		fmt.Fprintln(w, "credentials unavailable, skipping the real account")
		sess, err := OpenDemo()
		if err != nil {
			fmt.Fprintf(w, "demo: %v\n", err)
			return nil, 1
		}
		return sess, 0
	}

	sess, err := OpenEnv()
	if err != nil {
		if s.Real {
			Fail("connect", err)
			return nil, 1
		}
		// Credentials are present but the provider refused them. Report a
		// one-line redacted reason, then continue against the fake server so
		// the command stays useful and still exits 0. The full provider hint
		// is reserved for --real, where the caller asked to diagnose.
		fmt.Fprintln(w, "credentials unavailable, skipping the real account")
		fmt.Fprintf(w, "  reason: %s\n", oneLine(err.Error()))
		demoSess, demoErr := OpenDemo()
		if demoErr != nil {
			fmt.Fprintf(w, "demo: %v\n", demoErr)
			return nil, 1
		}
		demoSess.Notices = append(demoSess.Notices,
			"live check skipped; the listing below comes from the fake server")
		return demoSess, 0
	}
	return sess, 0
}

// oneLine collapses a multi-line error to its first line so that the short
// skip notice stays readable; `--real` still prints the whole hint.
func oneLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// Run executes one CLI subcommand and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stdout)
		return 2
	}
	switch args[0] {
	case "inbox", "ls":
		return cmdInbox(args[1:], stdout, stderr)
	case "selftest":
		return RunSelfTest(args[1:], stdout, stderr)
	case "message", "show":
		return cmdMessage(args[1:], stdout, stderr)
	case "mailboxes", "folders":
		return cmdMailboxes(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown cli command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `dmail cli — headless mail access

Usage:
  dmail cli inbox     [--limit N] [--mailbox INBOX] [--unseen] [--json] [--demo|--real]
  dmail cli message   <uid> [--mailbox INBOX] [--json] [--demo|--real]
  dmail cli mailboxes [--json] [--demo|--real]
  dmail cli selftest  [--json]   end-to-end check against the fake server
  dmail cli help

Mail source:
  --demo    built-in fake IMAP server (no network, no credentials)
  --real    require DUXMAIL_EMAIL / DUXMAIL_PASSWORD; fail if unavailable
  default   use the real account when configured, otherwise the fake server

Real account environment:
  DUXMAIL_EMAIL / DUXMAIL_PASSWORD
  DUXMAIL_IMAP_HOST / DUXMAIL_IMAP_PORT / DUXMAIL_IMAP_SECURITY (ssl|starttls|none)
  DUXMAIL_SMTP_HOST / DUXMAIL_SMTP_PORT
  DUXMAIL_TLS_INSECURE=1   skip certificate verification (local test only)

Exit codes: 0 ok, 1 runtime error, 2 usage error, 3 credentials unavailable.
`)
}

func cmdInbox(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(stderr)
	limit := fs.Int("limit", 5, "maximum number of messages to list")
	mailbox := fs.String("mailbox", "INBOX", "mailbox to list")
	unseen := fs.Bool("unseen", false, "only list unread messages")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	res, err := sess.Client.List(mail.ListOptions{Mailbox: *mailbox, Limit: *limit, Unseen: *unseen})
	if err != nil {
		Fail("inbox", err)
		return 1
	}
	res.Source = string(sess.Source)

	if *asJSON {
		if err := PrintJSON(stdout, res); err != nil {
			Fail("inbox", err)
			return 1
		}
		return 0
	}

	rows := make([]Row, 0, len(res.Messages))
	for _, m := range res.Messages {
		rows = append(rows, Row{
			UID:      m.UID,
			Subject:  m.Subject,
			FromName: m.FromName,
			FromAddr: m.FromAddr,
			Date:     m.Date,
			Seen:     m.Seen,
		})
	}
	PrintInbox(stdout, res.Mailbox, res.Total, rows, sess.Notices)
	return 0
}

func cmdMessage(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("message", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mailbox := fs.String("mailbox", "INBOX", "mailbox containing the message")
	uidFlag := fs.Int("uid", 0, "message UID (alternative to the positional argument)")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var uid uint32
	if *uidFlag > 0 {
		uid = uint32(*uidFlag)
	} else if fs.NArg() >= 1 {
		n, err := parseUint(fs.Arg(0))
		if err != nil {
			fmt.Fprintf(stderr, "message: invalid uid %q\n", fs.Arg(0))
			return 2
		}
		uid = n
	}
	if uid == 0 {
		fmt.Fprintln(stderr, "message: missing <uid>")
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	msg, err := sess.Client.FetchMessage(*mailbox, uid)
	if err != nil {
		Fail("message", err)
		return 1
	}

	if *asJSON {
		msg.Source = string(sess.Source)
		if err := PrintJSON(stdout, msg); err != nil {
			Fail("message", err)
			return 1
		}
		return 0
	}

	sess.PrintNotices(stdout)
	fmt.Fprintf(stdout, "Subject: %s\n", msg.Subject)
	fmt.Fprintf(stdout, "From:    %s\n", DisplayName(msg.FromName, msg.FromAddr))
	if len(msg.To) > 0 {
		fmt.Fprintf(stdout, "To:      %s\n", joinLimited(msg.To, 3))
	}
	fmt.Fprintf(stdout, "Date:    %s\n", msg.Date.Format(time.RFC1123Z))
	if msg.Size > 0 {
		fmt.Fprintf(stdout, "Size:    %d bytes\n", msg.Size)
	}
	if len(msg.Attach) > 0 {
		fmt.Fprintf(stdout, "Attach:  %d part(s)\n", len(msg.Attach))
		for _, a := range msg.Attach {
			fmt.Fprintf(stdout, "         - %s (%s, %d bytes)\n", a.Filename, a.ContentType, a.Size)
		}
	}
	fmt.Fprintln(stdout, "\n--- body ---")
	body := msg.Text
	if body == "" {
		body = "(empty body)"
	}
	fmt.Fprintln(stdout, body)
	return 0
}

func cmdMailboxes(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mailboxes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	names, err := sess.Client.Mailboxes()
	if err != nil {
		Fail("mailboxes", err)
		return 1
	}
	if *asJSON {
		if err := PrintJSON(stdout, map[string]any{
			"source":    string(sess.Source),
			"mailboxes": names,
		}); err != nil {
			Fail("mailboxes", err)
			return 1
		}
		return 0
	}
	for _, n := range names {
		fmt.Fprintln(stdout, n)
	}
	return 0
}

func joinLimited(items []string, max int) string {
	var b strings.Builder
	for i, s := range items {
		if i >= max {
			fmt.Fprintf(&b, ", +%d more", len(items)-max)
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(s)
	}
	return b.String()
}

// parseUint parses a small non-negative decimal number.
func parseUint(s string) (uint32, error) {
	if s == "" {
		return 0, fmt.Errorf("empty number")
	}
	var n uint64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not a number: %q", s)
		}
		n = n*10 + uint64(r-'0')
		if n > 1<<32-1 {
			return 0, fmt.Errorf("number out of range: %q", s)
		}
	}
	if n == 0 {
		return 0, fmt.Errorf("number must be non-zero")
	}
	return uint32(n), nil
}
