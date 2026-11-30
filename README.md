# dux-mail

A mail client for the Dux Shell (DMS) desktop, in the style of dux-files and
dux-calendar. One binary, `dmail`, with a headless CLI, a daemon, and a QML
interface.

**Status: phase 1 — skeleton and read-only CLI.** Sending, IPC and QML arrive
in later phases; see `docs/ARCH.md` for the layering and the roadmap.

## Build

```sh
make check      # gofmt + vet + tests (this is what CI runs)
make build      # -> ./dmail
make selftest   # end-to-end against the built-in fake server
```

Requires Go 1.24+; developed against Go 1.27. No CGO, no Qt for the CLI.

## Try it without an account

The CLI ships with an in-process fake IMAP server, so nothing needs network
access or credentials:

```console
$ ./dmail cli inbox --limit 5 --demo
# using the built-in fake IMAP server (no network, no credentials)
INBOX — 4 message(s) total, showing 4
#   UID     FROM               DATE         SUBJECT
1*  3       王五               2025-11-30   HTML only message
2*  2       李四               2025-11-30   带附件的邮件
3*  1       张三               2025-11-30   测试邮件一
4*  4       bot                2025-11-21   最旧的一封
```

```console
$ ./dmail selftest
dmail selftest — source=demo

  [PASS] start fake server            127.0.0.1:36227
  [PASS] SELECT INBOX                 ok
  [PASS] FETCH summaries              4 message(s), 4 total
  [PASS] MIME plain body              94 bytes, subject "测试邮件一"
  [PASS] MIME attachment              report.pdf (application/pdf, 19 bytes)
  [PASS] MIME html fallback           59 bytes html -> 17 bytes text
  [PASS] STORE \Seen + unseen filter  3 unseen left
  [PASS] LIST mailboxes               Drafts, INBOX, Sent, Trash

9 passed, 0 failed in 9ms
```

## Using a real account

```sh
export DUXMAIL_EMAIL='you@example.com'
export DUXMAIL_PASSWORD='...'          # prefer a client-specific password
./dmail cli inbox --limit 5 --json
```

Optional overrides: `DUXMAIL_IMAP_HOST`, `DUXMAIL_IMAP_PORT`,
`DUXMAIL_IMAP_SECURITY` (`ssl`|`starttls`|`none`), `DUXMAIL_SMTP_HOST`,
`DUXMAIL_SMTP_PORT`. `DUXMAIL_TLS_INSECURE=1` disables certificate
verification and is meant for local test servers only.

If the provider rejects the credentials, the CLI prints a one-line redacted
reason and continues against the fake server, exiting `0`. Use `--real` to
make that failure fatal and print the full provider hint.

### Alibaba enterprise mail (Qiye/Alimail)

Defaults target `imap.qiye.aliyun.com:993` and `smtp.qiye.aliyun.com:465`, both
implicit TLS. Login failures there are usually account-side, not client-side:
IMAP/SMTP must be enabled in the webmail settings, and third-party clients
generally need a dedicated client password rather than the account password.
Check the webmail UI before retrying — repeated failures can lock the account.

## Commands

```
dmail cli inbox     [--limit N] [--mailbox NAME] [--unseen] [--json] [--demo|--real]
dmail cli message   <uid> [--mailbox NAME] [--json] [--demo|--real]
dmail cli mailboxes [--json] [--demo|--real]
dmail selftest      [--json]
dmail version
```

Exit codes: `0` ok, `1` runtime error, `2` usage error, `3` credentials
unavailable.

## Security notes

Passwords are never written to the tree, to logs, or to JSON output. Errors are
scrubbed before printing, addresses are masked as `b***@domain`, and `.env`
files are git-ignored. See `docs/ARCH.md` for the full set of rules.

## Layout

```
cmd/dmail            entry point and dispatch
internal/cli         CLI presentation, source resolution, selftest
internal/config      account model, environment loading, redaction
internal/mail        IMAP transport and MIME parsing
internal/testmail    in-process fake IMAP server
docs/                architecture notes
```
