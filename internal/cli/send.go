package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	app "duxmail/internal/config"
	"duxmail/internal/mail"
)

// RunSend implements `dmail cli send`.
//
// The three safety rules are enforced here, in this order, before anything
// touches the network:
//
//  1. the recipient must be in the allowlist;
//  2. the message must be confirmed with --yes;
//  3. --dry-run stops after rendering the exact bytes that would be sent.
//
// Order matters: the allowlist is checked first so that a mistaken recipient
// is reported even on a dry run, and confirmation is never silently implied.
func RunSend(args []string, stdout, stderr io.Writer) int {
	return runSend(args, stdout, stderr)
}

func runSend(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	to := fs.String("to", "", "recipient address(es), comma separated")
	cc := fs.String("cc", "", "cc address(es), comma separated")
	subject := fs.String("subject", "", "subject line")
	body := fs.String("body", "", "plain-text body")
	bodyFile := fs.String("body-file", "", "read the body from a file ('-' for stdin)")
	attach := fs.String("attach", "", "comma-separated file paths to attach")
	yes := fs.Bool("yes", false, "confirm and actually send")
	dryRun := fs.Bool("dry-run", false, "render the message without sending it")
	from := fs.String("from", "", "sender address (defaults to the account)")
	if _, err := parseArgs(fs, args); err != nil {
		return 2
	}

	recipients := splitAddressList(*to)
	if len(recipients) == 0 {
		fmt.Fprintln(stderr, "send: --to is required")
		return 2
	}
	ccList := splitAddressList(*cc)

	// --- rule 1: allowlist ------------------------------------------------
	// Checked before the account is resolved and long before the network is
	// touched: a mistaken recipient must be rejected even on a machine whose
	// configuration is broken, and no code path may bypass this check.
	policy := app.SendAllowlistFromEnv()
	if aerr := policy.CheckRecipients(append(append([]string{}, recipients...), ccList...)); aerr != nil {
		fmt.Fprintf(stderr, "send: %v\n", aerr)
		fmt.Fprintf(stderr, "send: %s\n", policy.Describe())
		return 4
	}

	// Resolve the account: the sender address and SMTP endpoint come from it.
	res, err := app.NewResolver()
	if err != nil {
		Fail("send", err)
		return 1
	}
	acc, err := res.Resolve("")
	if err != nil {
		Fail("send", err)
		return 3
	}
	if *from != "" {
		acc.Email = *from
	}

	sender := mail.NewSender(acc)

	out := &mail.Outgoing{
		From:     acc.Email,
		FromName: acc.Name,
		To:       recipients,
		CC:       ccList,
		Subject:  *subject,
	}

	// Body from a flag or a file, never both.
	if *body != "" && *bodyFile != "" {
		fmt.Fprintln(stderr, "send: use either --body or --body-file, not both")
		return 2
	}
	switch {
	case *body != "":
		out.Body = *body
	case *bodyFile != "":
		data, rerr := readBodyFile(*bodyFile)
		if rerr != nil {
			fmt.Fprintf(stderr, "send: %v\n", rerr)
			return 1
		}
		out.Body = data
	}

	for _, p := range splitAddressList(*attach) {
		info, serr := os.Stat(p)
		if serr != nil {
			fmt.Fprintf(stderr, "send: attachment %s: %v\n", p, serr)
			return 1
		}
		if info.IsDir() {
			fmt.Fprintf(stderr, "send: attachment %s is a directory\n", p)
			return 1
		}
		out.Attachments = append(out.Attachments, mail.OutgoingAttachment{Path: p})
	}

	// --- rule 2: confirmation --------------------------------------------
	// Confirmation is required for delivery, not for previewing. A dry run is
	// itself a safe action, so demanding --yes to see the message would train
	// people to add --yes reflexively — exactly the habit this guard exists to
	// prevent.
	summary, serr := sender.Summarise(out)
	if serr != nil {
		Fail("send", serr)
		return 1
	}
	printSendSummary(stdout, summary)
	if !*yes && !*dryRun {
		fmt.Fprintln(stderr, "\nsend: refusing to send without confirmation")
		fmt.Fprintln(stderr, "send: review the summary above, then re-run with --yes")
		fmt.Fprintln(stderr, "send: add --dry-run to preview the message without sending it")
		return 5
	}

	// --- rule 3: dry run --------------------------------------------------
	raw, sendErr := sender.Send(out, mail.SendOptions{DryRun: *dryRun})
	if sendErr != nil {
		Fail("send", sendErr)
		return 1
	}

	if *dryRun {
		fmt.Fprintln(stdout, "\n--- dry run: message that would be sent ---")
		fmt.Fprintln(stdout, string(raw))
		fmt.Fprintln(stdout, "--- end of message (nothing was sent) ---")
		return 0
	}

	fmt.Fprintf(stdout, "\nsent %s to %s\n", mail.HumanBytes(int64(len(raw))),
		strings.Join(out.To, ", "))
	return 0
}

// printSendSummary writes the pre-flight confirmation block.
func printSendSummary(w io.Writer, s mail.SendSummary) {
	fmt.Fprintln(w, "About to send:")
	fmt.Fprintf(w, "  from:        %s\n", s.From)
	fmt.Fprintf(w, "  to:          %s\n", strings.Join(s.To, ", "))
	if len(s.CC) > 0 {
		fmt.Fprintf(w, "  cc:          %s\n", strings.Join(s.CC, ", "))
	}
	fmt.Fprintf(w, "  subject:     %s\n", orPlaceholder(s.Subject, "(no subject)"))
	fmt.Fprintf(w, "  attachments: %d\n", s.Attachments)
	fmt.Fprintf(w, "  size:        %s\n", mail.HumanBytes(s.TotalBytes))
	fmt.Fprintf(w, "  %s\n", s.Allowlist)
}

func orPlaceholder(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// readBodyFile reads a body from a path, or from stdin for "-".
func readBodyFile(path string) (string, error) {
	if path == "-" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		return string(data), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read body file %s: %w", filepath.Base(path), err)
	}
	return string(data), nil
}

// splitAddressList parses a comma- or semicolon-separated address list.
func splitAddressList(s string) []string {
	s = strings.ReplaceAll(s, ";", ",")
	var out []string
	for _, part := range strings.Split(s, ",") {
		if addr := strings.TrimSpace(part); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}

var _ = errors.Is
