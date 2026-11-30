// Command dmail is the dux-mail client.
//
// Subcommands:
//
//	dmail cli ...     headless mail access (no GUI dependencies)
//	dmail daemon      long-running IMAP/SMTP + IPC server (phase 2)
//	dmail ui          QML interface, loaded by dux-qt-base (phase 3)
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"

	"duxmail/internal/cli"
	"duxmail/internal/daemoncmd"
	"duxmail/internal/uicmd"
	"duxmail/internal/version"
)

func main() {
	// dux-qt-base's dqb_main must run on the process's main thread. The main
	// goroutine starts there, and locking it means it cannot migrate before the
	// UI runtime is entered (uicmd locks again defensively around the call).
	runtime.LockOSThread()
	os.Exit(run(os.Args[1:]))
}

// run dispatches a command line with the process's standard streams.
func run(args []string) int {
	return runWith(args, os.Stdout, os.Stderr)
}

// runWith dispatches a command line with explicit streams, which keeps the
// entry point testable.
func runWith(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "dmail %s — dux-mail client\n\n", version.Version)
		rootUsage(stderr)
		return 2
	}
	switch args[0] {
	case "cli":
		return cli.Run(args[1:], stdout, stderr)
	case "selftest":
		return cli.RunSelfTest(args[1:], stdout, stderr)
	case "draft":
		// Top-level form: `dmail draft save ...`.
		return cli.RunDraft(args[1:], stdout, stderr)
	case "attachment":
		// Top-level form: `dmail attachment download ...`.
		return cli.RunAttachment(args[1:], stdout, stderr)
	case "status":
		// Top-level form: `dmail status` (the `cli status` spelling also works).
		return cli.RunStatus(args[1:], stdout, stderr)
	case "accounts":
		return cli.RunAccounts(args[1:], stdout, stderr)
	case "daemon":
		return daemoncmd.Run(args[1:], stdout, stderr)
	case "ui":
		return uicmd.Run(args[1:], stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "dmail %s\n", version.Version)
		return 0
	case "help", "-h", "--help":
		rootUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		rootUsage(stderr)
		return 2
	}
}

func rootUsage(w io.Writer) {
	fmt.Fprint(w, `dmail — dux-mail client

Usage:
  dmail status [--json] daemon state, credential backend, accounts
  dmail accounts [list] | set-password <email> --stdin
  dmail cli <command>   headless mail access (inbox, message, folders)
  dmail draft save ...  store a draft via IMAP APPEND (never SMTP)
  dmail attachment download ...  stream an attachment to disk
  dmail selftest        end-to-end check against the built-in fake server
  dmail daemon          IMAP/SMTP daemon with Unix-socket IPC
                        (status | stop | --background)
  dmail ui              QML interface loaded by dux-qt-base
  dmail version
  dmail help

Run `+"`dmail cli help`"+` for CLI details.
`)
}
