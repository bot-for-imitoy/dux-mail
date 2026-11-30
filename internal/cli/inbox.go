// Package cli implements the `dmail cli ...` subcommands: headless mail
// access with no GUI dependency.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// SourceFlags is the shared "where does mail come from" flag group.
type SourceFlags struct {
	Demo   bool
	Real   bool
	Direct bool
	NoIPC  bool
}

// Bind registers the source flags on fs.
func (s *SourceFlags) Bind(fs *flag.FlagSet) {
	fs.BoolVar(&s.Demo, "demo", false, "use the built-in fake IMAP server (no network, no credentials)")
	fs.BoolVar(&s.Real, "real", false, "require a real account; fail instead of falling back to the fake server")
	fs.BoolVar(&s.Direct, "direct", false, "skip the daemon and connect straight to the IMAP server")
	fs.BoolVar(&s.NoIPC, "no-ipc", false, "alias for --direct")
}

// Open resolves which mail source to use and connects.
//
// Resolution order:
//  1. --demo                 -> fake server, always.
//  2. --direct / --no-ipc    -> connect straight to the account, never the daemon.
//  3. daemon running         -> use it (this is the normal path).
//  4. daemon absent          -> connect directly, and say so.
//  5. no usable account      -> fake server, and say so.
//
// With --real every failure is fatal and the full provider hint is printed.
// Without it, the command degrades to the next source so that a broken test
// account never breaks `make check`.
func (s *SourceFlags) Open(w io.Writer) (*Session, int) {
	if s.Demo && (s.Real || s.Direct || s.NoIPC) {
		fmt.Fprintln(w, "flags: --demo cannot be combined with --real/--direct")
		return nil, 2
	}
	if s.Real && (s.Direct || s.NoIPC) {
		fmt.Fprintln(w, "flags: --real cannot be combined with --direct")
		return nil, 2
	}
	direct := s.Direct || s.NoIPC

	if s.Demo {
		sess, err := OpenDemo()
		if err != nil {
			fmt.Fprintf(w, "demo: %v\n", err)
			return nil, 1
		}
		return sess, 0
	}

	if !direct {
		sess, err := OpenDaemon()
		switch {
		case err == nil:
			return sess, 0
		case !errors.Is(err, ipc.ErrDaemonUnavailable):
			// A live daemon answered with something unexpected.
			if s.Real {
				Fail("daemon", err)
				return nil, 1
			}
			fmt.Fprintf(w, "daemon error, falling back to a direct connection: %s\n", errHint(err))
		}
	}

	if !CredentialsPresent() {
		if s.Real {
			fmt.Fprintln(w, "credentials unavailable: set DUXMAIL_EMAIL and DUXMAIL_PASSWORD, or write config.toml")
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

	sess, err := OpenDirect()
	if err != nil {
		if s.Real {
			Fail("connect", err)
			return nil, 1
		}
		// Credentials are present but unusable. Report a one-line redacted
		// reason, then continue against the fake server. The full provider
		// hint is reserved for --real, where the caller asked to diagnose.
		fmt.Fprintln(w, "credentials unusable, skipping the real account")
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
	if !direct {
		sess.Notices = append(sess.Notices, noticeDirect)
	}
	return sess, 0
}

// splitArgs separates flags from positional arguments so that flags may appear
// after positionals, e.g. `dmail cli message 154 --json`.
//
// Go's flag package stops parsing at the first non-flag argument, which would
// silently ignore every flag that follows a UID. This helper walks the list,
// keeps flags (and their values, for non-boolean flags) in order, and returns
// the remaining positionals separately.
func splitArgs(fs *flag.FlagSet, args []string) (flags, positional []string) {
	isBool := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		if bv, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bv.IsBoolFlag() {
			isBool[f.Name] = true
		}
	})

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			// Everything after -- is positional by convention.
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}

		name := strings.TrimLeft(a, "-")
		hasInlineValue := strings.Contains(name, "=")
		if hasInlineValue {
			name = name[:strings.Index(name, "=")]
		}
		flags = append(flags, a)

		if hasInlineValue || isBool[name] {
			continue
		}
		// A non-boolean flag consumes the next argument as its value.
		if i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	return flags, positional
}

// parseArgs parses args allowing flags after positionals, returning the
// positionals that were not consumed by the flag set.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	flags, positional := splitArgs(fs, args)
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	// fs.Parse may still have its own positionals if the caller passed --;
	// merge them while preserving order.
	return append(fs.Args(), positional...), nil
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
	case "status":
		return RunStatus(args[1:], stdout, stderr)
	case "unseen":
		return RunUnseen(args[1:], stdout, stderr)
	case "flag":
		return RunFlag(args[1:], stdout, stderr)
	case "send":
		return RunSend(args[1:], stdout, stderr)
	case "draft":
		return RunDraft(args[1:], stdout, stderr)
	case "attachment":
		return RunAttachment(args[1:], stdout, stderr)
	case "accounts":
		return RunAccounts(args[1:], stdout, stderr)
	case "message", "show":
		return cmdMessage(args[1:], stdout, stderr)
	case "mailboxes":
		return cmdMailboxes(args[1:], stdout, stderr)
	case "folders":
		return RunFolders(args[1:], stdout, stderr)
	case "folder-create":
		return RunFolderCreate(args[1:], stdout, stderr)
	case "folder-rename":
		return RunFolderRename(args[1:], stdout, stderr)
	case "folder-delete":
		return RunFolderDelete(args[1:], stdout, stderr)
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
  dmail cli mailboxes [--json] [--demo|--real]   bare names
  dmail cli folders   [--json] [--refresh]       names + roles + counts
  dmail cli folder-create NAME [--dry-run]
  dmail cli folder-rename FROM TO [--dry-run]
  dmail cli folder-delete NAME [--dry-run] [--yes]
  dmail cli selftest  [--json]   end-to-end check against the fake server
  dmail cli unseen    [--mailbox NAME] [--json]   unread count (no side effects)
  dmail cli flag      <uid> --seen|--unread       explicit \Seen change
  dmail cli send      --to ADDR --subject S --body TEXT [--attach F]
                      [--dry-run] [--yes]   send mail (allowlisted only)
  dmail cli draft save [--to A] [--subject S] [--body TEXT]
                      [--dry-run] [--yes]   store via IMAP APPEND (no SMTP)
  dmail cli attachment download --uid N --part N [--dest DIR]
                      [--dry-run] [--yes]   stream a MIME part to disk
  dmail cli accounts  [list] [--json]
  dmail cli accounts  set-password <email> --stdin
  dmail cli help

Top-level equivalents (same behaviour, shorter):
  dmail status        [--json]   daemon state, credential backend, accounts
  dmail accounts      [list] | set-password <email> --stdin

  "dmail cli status" and "dmail cli accounts" remain accepted aliases: they
  forward to the top-level commands, so existing scripts keep working.

Folder changes (create/rename/delete) go through the daemon: it owns the
  per-account folder cache and the post-rename UIDVALIDITY check. With no
  daemon running they fail with a hint instead of guessing. INBOX can never be
  renamed or deleted (RFC 7044). Deleting a folder that still holds mail needs
  --yes; --dry-run prints the exact IMAP commands and how much mail is at risk.

Sending safety:
  Recipients must be on the allowlist (default: bot@imitoy.top only; override
  with DUXMAIL_SEND_ALLOWLIST=a@x,b@y, or set it empty to disable sending).
  --dry-run prints the exact message and sends nothing; it needs no --yes.
  A real send requires --yes; without it dmail refuses after showing a summary.

Mail source:
  --demo    built-in fake IMAP server (no network, no credentials)
  --real    require DUXMAIL_EMAIL / DUXMAIL_PASSWORD; fail if unavailable
  default   use the real account when configured, otherwise the fake server

Real account environment:
  DUXMAIL_EMAIL / DUXMAIL_PASSWORD
  DUXMAIL_IMAP_HOST / DUXMAIL_IMAP_PORT / DUXMAIL_IMAP_SECURITY (ssl|starttls|none)
  DUXMAIL_SMTP_HOST / DUXMAIL_SMTP_PORT
  DUXMAIL_TLS_INSECURE=1   skip certificate verification (local test only)

Credential backend:
  The system keyring (Secret Service) is used when reachable. Otherwise dmail
  falls back to a 0600 file, which is UNENCRYPTED, and says so loudly in
  "dmail status" and in the daemon log. Set DUXMAIL_CREDENTIAL_BACKEND=file
  or =keyring to pin a backend explicitly.

Exit codes: 0 ok, 1 runtime error, 2 usage error, 3 credentials unavailable.
`)
}

func cmdInbox(args []string, stdout, stderr io.Writer) int {
	return runInbox(args, stdout, stderr)
}

// runInbox implements `dmail cli inbox`.
func runInbox(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(stderr)
	limit := fs.Int("limit", 5, "maximum number of messages to list")
	mailbox := fs.String("mailbox", "INBOX", "mailbox to list")
	unseen := fs.Bool("unseen", false, "only list unread messages")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	var src SourceFlags
	src.Bind(fs)
	if _, err := parseArgs(fs, args); err != nil {
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	res, err := sess.List(mail.ListOptions{Mailbox: *mailbox, Limit: *limit, Unseen: *unseen})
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
	positional, err := parseArgs(fs, args)
	if err != nil {
		return 2
	}

	var uid uint32
	if *uidFlag > 0 {
		uid = uint32(*uidFlag)
	} else if len(positional) >= 1 {
		n, perr := parseUint(positional[0])
		if perr != nil {
			fmt.Fprintf(stderr, "message: invalid uid %q\n", positional[0])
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

	msg, err := sess.FetchMessage(*mailbox, uid)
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
	if _, err := parseArgs(fs, args); err != nil {
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	names, err := sess.Mailboxes()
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
