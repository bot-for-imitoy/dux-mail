package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"duxmail/internal/ipc"
)

// errDraftsNeedDaemon explains why drafts are daemon-only: the daemon holds the
// IMAP session and the local draft pointer, and it is the only place where the
// append-then-delete order can be enforced.
var errDraftsNeedDaemon = fmt.Errorf("saving a draft needs the dmail daemon: start it with `dmail daemon --background`")

// SaveDraft stores a draft through the daemon. It never sends: the daemon uses
// IMAP APPEND and the SMTP path is not reachable from here.
func (s *Session) SaveDraft(p ipc.DraftSaveParams) (*ipc.DraftSaveData, error) {
	if s.IPC == nil {
		return nil, errDraftsNeedDaemon
	}
	var out ipc.DraftSaveData
	if _, err := s.IPC.Call(ipc.MethodDraftSave, p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RunDraft implements `dmail draft <subcommand>`.
func RunDraft(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, `usage: dmail draft save --subject S --body TEXT [--to ADDR] [--dry-run] [--yes]`)
		return 2
	}
	switch args[0] {
	case "save":
		return RunDraftSave(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, `dmail draft — draft mailbox operations

Usage:
  dmail draft save [--to ADDR[,ADDR]] [--cc LIST] [--bcc LIST]
                   [--subject S] [--body TEXT | --body-file PATH]
                   [--mailbox NAME] [--uid N] [--message-id ID]
                   [--dry-run] [--yes] [--json]

Saving uses IMAP APPEND with exactly the \Draft flag (never \Seen) and never
touches SMTP. Replacing an existing draft appends the new copy first and only
then deletes the old one, so an interrupted save cannot lose the text.

  --uid N          replace that draft (the UID from a previous save)
  --message-id ID  keep a stable identity so older copies are found and removed
  --dry-run        print the IMAP commands and the rendered message; stores nothing
  --yes            required to store the draft

Requires the daemon (dmail daemon --background).
`)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown draft command %q\n\n", args[0])
		fmt.Fprintln(stderr, `usage: dmail draft save --subject S --body TEXT [--dry-run] [--yes]`)
		return 2
	}
}

// RunDraftSave implements `dmail draft save`.
func RunDraftSave(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("draft save", flag.ContinueOnError)
	fs.SetOutput(stderr)
	to := fs.String("to", "", "recipient(s), comma-separated")
	cc := fs.String("cc", "", "cc recipient(s), comma-separated")
	bcc := fs.String("bcc", "", "bcc recipient(s), comma-separated")
	subject := fs.String("subject", "", "subject")
	body := fs.String("body", "", "plain-text body")
	bodyFile := fs.String("body-file", "", "read the body from this file (\"-\" for stdin)")
	mailbox := fs.String("mailbox", "", "drafts mailbox (default: the cached drafts role, else Drafts)")
	uid := fs.Uint("uid", 0, "replace this draft UID")
	messageID := fs.String("message-id", "", "stable Message-ID for idempotent replacement")
	dryRun := fs.Bool("dry-run", false, "print the plan and the rendered message, store nothing")
	yes := fs.Bool("yes", false, "confirm that the draft is stored on the server")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	if _, err := parseArgs(fs, args); err != nil {
		return 2
	}

	text := *body
	if *bodyFile != "" {
		var data []byte
		var err error
		if *bodyFile == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(*bodyFile)
		}
		if err != nil {
			Fail("draft save", err)
			return 1
		}
		text = string(data)
	}
	if strings.TrimSpace(text) == "" && strings.TrimSpace(*subject) == "" {
		fmt.Fprintln(stderr, "draft save: a draft needs a subject or a body")
		return 2
	}

	sess, err := OpenDaemon()
	if err != nil {
		Fail("draft save", fmt.Errorf("%w (%v)", errDraftsNeedDaemon, err))
		return 1
	}
	defer sess.Close()

	data, err := sess.SaveDraft(ipc.DraftSaveParams{
		Mailbox:   *mailbox,
		UID:       uint32(*uid),
		To:        splitAddrs(*to),
		CC:        splitAddrs(*cc),
		BCC:       splitAddrs(*bcc),
		Subject:   *subject,
		Body:      text,
		MessageID: *messageID,
		Confirmed: *yes,
		DryRun:    *dryRun,
	})
	if err != nil {
		Fail("draft save", err)
		return 1
	}

	if *asJSON {
		if err := PrintJSON(stdout, data); err != nil {
			Fail("draft save", err)
			return 1
		}
		return 0
	}

	if *dryRun {
		fmt.Fprintln(stdout, "# plan (dry run, nothing stored):")
	} else {
		fmt.Fprintln(stdout, "# plan (executed):")
	}
	for _, line := range data.Plan {
		fmt.Fprintf(stdout, "  %s\n", line)
	}
	if data.Warning != "" {
		fmt.Fprintf(stdout, "# warning: %s\n", data.Warning)
	}

	if *dryRun {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "--- rendered message ---")
		fmt.Fprint(stdout, data.Preview)
		if !strings.HasSuffix(data.Preview, "\n") {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintln(stdout, "--- end (nothing was stored) ---")
		return 0
	}

	switch {
	case data.Replaced:
		fmt.Fprintf(stdout, "draft saved to %q as uid %d; the previous copy was removed\n",
			data.Mailbox, data.UID)
	case data.UID != 0:
		fmt.Fprintf(stdout, "draft saved to %q as uid %d\n", data.Mailbox, data.UID)
	default:
		fmt.Fprintf(stdout, "draft saved to %q\n", data.Mailbox)
	}
	if data.MessageID != "" {
		fmt.Fprintf(stdout, "message-id: %s\n", data.MessageID)
	}
	return 0
}

// splitAddrs parses a comma-separated address list.
func splitAddrs(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
