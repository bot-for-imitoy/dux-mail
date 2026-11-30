package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"duxmail/internal/mail"
)

// Check is one assertion in a selftest run.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// SelfTestResult is the report emitted by `dmail selftest`.
type SelfTestResult struct {
	Source  string  `json:"source"`
	Elapsed string  `json:"elapsed"`
	Passed  int     `json:"passed"`
	Failed  int     `json:"failed"`
	Checks  []Check `json:"checks"`
}

func (r *SelfTestResult) ok(name string, detail string) {
	r.Checks = append(r.Checks, Check{Name: name, OK: true, Detail: detail})
	r.Passed++
}

func (r *SelfTestResult) fail(name string, err error) {
	r.Checks = append(r.Checks, Check{Name: name, OK: false, Detail: err.Error()})
	r.Failed++
}

// RunSelfTest exercises the full chain against the fake server, then checks
// the daemon IPC path end to end (start daemon -> list through IPC -> stop).
func RunSelfTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("selftest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	skipIPC := fs.Bool("no-ipc", false, "skip the daemon IPC checks")
	keepSocket := fs.Bool("keep-socket", false, "leave the test daemon socket behind for inspection")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	start := time.Now()
	res := &SelfTestResult{Source: string(SourceDemo)}

	sess, err := OpenDemo()
	if err != nil {
		res.fail("start fake server", err)
		return report(res, *asJSON, stdout, stderr, start)
	}
	defer sess.Close()
	res.ok("start fake server", sess.Client.Address())

	if _, err := sess.Client.Select("INBOX"); err != nil {
		res.fail("SELECT INBOX", err)
		return report(res, *asJSON, stdout, stderr, start)
	}
	res.ok("SELECT INBOX", "ok")

	list, err := sess.List(mail.ListOptions{Limit: 5})
	if err != nil {
		res.fail("FETCH summaries", err)
		return report(res, *asJSON, stdout, stderr, start)
	}
	res.ok("FETCH summaries", fmt.Sprintf("%d message(s), %d total", len(list.Messages), list.Total))

	var attached, plain, html *mail.Summary
	for i := range list.Messages {
		m := &list.Messages[i]
		switch {
		case m.HasAttachments && attached == nil:
			attached = m
		case strings.HasPrefix(m.Subject, "HTML") && html == nil:
			html = m
		case plain == nil:
			plain = m
		}
	}
	if plain == nil || attached == nil || html == nil {
		res.fail("classify sample messages",
			fmt.Errorf("plain=%v attached=%v html=%v", plain != nil, attached != nil, html != nil))
		return report(res, *asJSON, stdout, stderr, start)
	}
	res.ok("classify sample messages", "plain, attachment and HTML samples found")

	body, err := sess.FetchMessage("INBOX", plain.UID)
	if err != nil {
		res.fail("FETCH body", err)
		return report(res, *asJSON, stdout, stderr, start)
	}
	if body.Text == "" {
		res.fail("MIME plain body", fmt.Errorf("empty body for uid %d", plain.UID))
	} else {
		res.ok("MIME plain body", fmt.Sprintf("%d bytes, subject %q", len(body.Text), body.Subject))
	}

	withAtt, err := sess.FetchMessage("INBOX", attached.UID)
	if err != nil {
		res.fail("MIME attachment", err)
		return report(res, *asJSON, stdout, stderr, start)
	}
	if len(withAtt.Attach) == 0 {
		res.fail("MIME attachment", fmt.Errorf("no attachment parsed for uid %d", attached.UID))
	} else {
		a := withAtt.Attach[0]
		res.ok("MIME attachment", fmt.Sprintf("%s (%s, %d bytes)", a.Filename, a.ContentType, a.Size))
	}

	htmlish, err := sess.FetchMessage("INBOX", html.UID)
	if err != nil {
		res.fail("MIME html fallback", err)
	} else if htmlish.HTML == "" || htmlish.Text == "" {
		res.fail("MIME html fallback",
			fmt.Errorf("html=%d bytes text=%d bytes", len(htmlish.HTML), len(htmlish.Text)))
	} else {
		res.ok("MIME html fallback", fmt.Sprintf("%d bytes html -> %d bytes text", len(htmlish.HTML), len(htmlish.Text)))
	}

	if err := sess.Client.MarkSeen("INBOX", html.UID); err != nil {
		res.fail("STORE \\Seen", err)
	} else {
		unseen, lerr := sess.List(mail.ListOptions{Limit: 10, Unseen: true})
		if lerr != nil {
			res.fail("SEARCH unseen", lerr)
		} else if len(unseen.Messages) != int(list.Total)-1 {
			res.fail("SEARCH unseen", fmt.Errorf("unseen=%d want %d", len(unseen.Messages), int(list.Total)-1))
		} else {
			res.ok("STORE \\Seen + unseen filter", fmt.Sprintf("%d unseen left", len(unseen.Messages)))
		}
	}

	boxes, err := sess.Mailboxes()
	if err != nil {
		res.fail("LIST mailboxes", err)
	} else if len(boxes) < 4 {
		res.fail("LIST mailboxes", fmt.Errorf("only %d mailbox(es): %v", len(boxes), boxes))
	} else {
		res.ok("LIST mailboxes", strings.Join(boxes, ", "))
	}

	if fl, ferr := sess.Folders(true); ferr != nil {
		res.fail("folders + special-use", ferr)
	} else if fl.Special["drafts"] == "" || fl.Special["sent"] == "" {
		res.fail("folders + special-use", fmt.Errorf("roles resolved: %v", fl.Special))
	} else {
		res.ok("folders + special-use", fmt.Sprintf("%d folder(s), drafts=%s sent=%s",
			len(fl.Folders), fl.Special["drafts"], fl.Special["sent"]))
	}

	if !*skipIPC {
		runIPCChecks(res, *keepSocket)
	}

	return report(res, *asJSON, stdout, stderr, start)
}

func report(res *SelfTestResult, asJSON bool, stdout, stderr io.Writer, start time.Time) int {
	res.Elapsed = time.Since(start).Round(time.Millisecond).String()
	if asJSON {
		_ = PrintJSON(stdout, res)
	} else {
		fmt.Fprintf(stdout, "dmail selftest — source=%s\n\n", res.Source)
		for _, c := range res.Checks {
			mark := "PASS"
			if !c.OK {
				mark = "FAIL"
			}
			fmt.Fprintf(stdout, "  [%s] %-28s %s\n", mark, c.Name, c.Detail)
		}
		fmt.Fprintf(stdout, "\n%d passed, %d failed in %s\n", res.Passed, res.Failed, res.Elapsed)
	}
	if res.Failed > 0 {
		return 1
	}
	return 0
}
