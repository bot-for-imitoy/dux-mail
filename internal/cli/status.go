package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	app "duxmail/internal/config"
	"duxmail/internal/ipc"
)

// RunStatus implements `dmail cli status`: it reports the daemon state, the
// credential backend (including the loud downgrade notice), and the account
// inventory. It works with or without a running daemon.
func RunStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	out := StatusReport{ProtocolVersion: ipc.Version}

	// Daemon half.
	daemonSess, err := OpenDaemon()
	switch {
	case err == nil:
		defer daemonSess.Close()
		st, serr := daemonSess.Status()
		if serr != nil {
			out.DaemonError = serr.Error()
		} else {
			out.Daemon = st
		}
	case errors.Is(err, ipc.ErrDaemonUnavailable):
		out.DaemonRunning = false
	default:
		out.DaemonError = err.Error()
	}
	if out.Daemon != nil {
		out.DaemonRunning = true
	}

	// Local half: works without a daemon.
	res, rerr := app.NewResolver()
	if rerr != nil {
		out.ConfigError = rerr.Error()
	} else {
		out.ConfigPath = res.Path()
		out.Accounts = res.Accounts()
		be := res.Backend()
		out.LocalCredential = CredentialView{
			Kind:    string(be.Kind),
			Secure:  be.Secure(),
			Warning: be.Warning(),
			Reason:  be.Reason,
			Path:    be.Path,
		}
	}

	if *asJSON {
		if err := PrintJSON(stdout, out); err != nil {
			fmt.Fprintf(stderr, "status: %v\n", err)
			return 1
		}
		return 0
	}

	printStatus(stdout, out)
	return 0
}

// StatusReport is the payload of `dmail cli status --json`.
type StatusReport struct {
	ProtocolVersion int                  `json:"protocol_version"`
	DaemonRunning   bool                 `json:"daemon_running"`
	Daemon          *ipc.StatusData      `json:"daemon,omitempty"`
	DaemonError     string               `json:"daemon_error,omitempty"`
	ConfigPath      string               `json:"config_path,omitempty"`
	ConfigError     string               `json:"config_error,omitempty"`
	Accounts        []app.AccountSummary `json:"accounts,omitempty"`
	LocalCredential CredentialView       `json:"local_credential"`
}

// CredentialView is the credential-store summary shown by status.
type CredentialView struct {
	Kind    string `json:"kind"`
	Secure  bool   `json:"secure"`
	Warning string `json:"warning,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Path    string `json:"path,omitempty"`
}

func printStatus(w io.Writer, out StatusReport) {
	fmt.Fprintf(w, "dmail status (protocol v%d)\n\n", out.ProtocolVersion)

	if out.DaemonRunning && out.Daemon != nil {
		st := out.Daemon
		fmt.Fprintf(w, "daemon:    running (pid %d, up %ds)\n", st.PID, st.UptimeSec)
		fmt.Fprintf(w, "socket:    %s\n", st.Socket)
	} else if out.DaemonError != "" {
		fmt.Fprintf(w, "daemon:    not reachable (%s)\n", out.DaemonError)
	} else {
		fmt.Fprintf(w, "daemon:    not running\n")
	}

	fmt.Fprintf(w, "config:    %s\n", orDash(out.ConfigPath))
	if out.ConfigError != "" {
		fmt.Fprintf(w, "           configuration error: %s\n", out.ConfigError)
	}

	// Credential backend: prefer the daemon's view when it is running, since
	// that is what actually decrypts mail.
	cred := out.LocalCredential
	scope := "cli"
	if out.Daemon != nil {
		cred = CredentialView{
			Kind:    out.Daemon.CredentialBackend,
			Secure:  out.Daemon.CredentialSecure,
			Warning: out.Daemon.CredentialWarning,
			Reason:  out.Daemon.CredentialReason,
			Path:    out.Daemon.CredentialPath,
		}
		scope = "daemon"
	}
	fmt.Fprintf(w, "credential: %s (%s process)\n", cred.Kind, scope)

	if cred.Secure {
		fmt.Fprintf(w, "           passwords are stored in the system keyring\n")
	} else {
		// Deliberately verbose: nobody should believe the keyring is in use.
		fmt.Fprintf(w, "\n  WARNING: passwords are NOT in the system keyring.\n")
		fmt.Fprintf(w, "  WARNING: %s\n", cred.Warning)
		if cred.Reason != "" {
			fmt.Fprintf(w, "  reason:  %s\n", cred.Reason)
		}
		fmt.Fprintf(w, "  Note: the credential file is unencrypted; anyone who can read\n")
		fmt.Fprintf(w, "        that file, or root, can read the passwords in plain text.\n")
	}

	if len(out.Accounts) == 0 {
		fmt.Fprintf(w, "\naccounts:  none configured\n")
		fmt.Fprintf(w, "           write %s or set DUXMAIL_EMAIL\n", orDash(out.ConfigPath))
		return
	}
	fmt.Fprintf(w, "\naccounts:  %d\n", len(out.Accounts))
	for _, a := range out.Accounts {
		mark := " "
		if a.Default {
			mark = "*"
		}
		pw := "no password"
		if a.HasPassword {
			pw = "password stored"
		}
		fmt.Fprintf(w, "  %s %-28s %s:%d  (%s)\n", mark, a.Email, a.IMAPHost, a.IMAPPort, pw)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// RunAccounts implements `dmail accounts`: list accounts and manage passwords.
func RunAccounts(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return listAccounts(args, stdout, stderr)
	}
	switch args[0] {
	case "list", "ls":
		return listAccounts(args[1:], stdout, stderr)
	case "set-password":
		return setPassword(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "accounts: unknown subcommand %q\n", args[0])
		fmt.Fprintln(stderr, "usage: dmail accounts [list] | set-password <email>")
		return 2
	}
}

func listAccounts(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("accounts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	res, err := app.NewResolver()
	if err != nil {
		fmt.Fprintf(stderr, "accounts: %v\n", err)
		return 1
	}
	accounts := res.Accounts()
	if *asJSON {
		if err := PrintJSON(stdout, map[string]any{
			"config_path": res.Path(),
			"accounts":    accounts,
		}); err != nil {
			fmt.Fprintf(stderr, "accounts: %v\n", err)
			return 1
		}
		return 0
	}
	if len(accounts) == 0 {
		fmt.Fprintf(stdout, "no accounts configured in %s\n", res.Path())
		return 0
	}
	for _, a := range accounts {
		mark := " "
		if a.Default {
			mark = "*"
		}
		fmt.Fprintf(stdout, "%s %s (%s:%d)\n", mark, a.Email, a.IMAPHost, a.IMAPPort)
	}
	return 0
}

// setPassword reads a password from stdin (never from argv, so it does not
// land in the shell history or the process table) and stores it.
func setPassword(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("accounts set-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fromStdin := fs.Bool("stdin", false, "read the password from stdin")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(stderr, "accounts set-password: missing <email>")
		return 2
	}
	email := fs.Arg(0)
	if !*fromStdin {
		fmt.Fprintln(stderr, "accounts set-password: pass --stdin and pipe the password, e.g.")
		// The '%s' here is literal shell syntax, not a format verb; vet cannot
		// tell, so build the line without a formatting directive.
		fmt.Fprintf(stderr, "  printf '%%s' \"$PASSWORD\" | dmail accounts set-password you@example.com --stdin\n")
		return 2
	}

	data, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
	if err != nil {
		fmt.Fprintf(stderr, "accounts set-password: read stdin: %v\n", err)
		return 1
	}
	password := trimTrailingNewlines(string(data))
	if password == "" {
		fmt.Fprintln(stderr, "accounts set-password: empty password on stdin")
		return 2
	}

	res, err := app.NewResolver()
	if err != nil {
		fmt.Fprintf(stderr, "accounts set-password: %v\n", err)
		return 1
	}
	if _, ok := res.Config().Find(email); !ok && os.Getenv("DUXMAIL_EMAIL") == "" {
		fmt.Fprintf(stderr, "accounts set-password: %s is not in %s\n", app.RedactEmail(email), res.Path())
		return 1
	}
	be, err := res.Store().SetPassword(email, password)
	if err != nil {
		fmt.Fprintf(stderr, "accounts set-password: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "stored password for %s in the %s backend\n", app.RedactEmail(email), be.Kind)
	if !be.Secure() {
		fmt.Fprintf(stdout, "\n  WARNING: %s\n", be.Warning())
	}
	return 0
}

func trimTrailingNewlines(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

var _ = time.Now
