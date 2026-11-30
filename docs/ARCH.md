# dux-mail architecture

`dux-mail` ships one binary, `dmail`, with three entry points that share the
same `internal/` packages:

| Subcommand | Purpose | GUI deps |
|---|---|---|
| `dmail cli` | headless mail access for scripts and terminals | none |
| `dmail daemon` | long-lived IMAP/SMTP + cache + IPC server (phase 2) | none |
| `dmail ui` | QML front end, loaded by dux-qt-base (phase 3) | Qt6/qml |

## Layers

```
cmd/dmail            argument parsing and subcommand dispatch
  internal/cli       CLI presentation: table rendering, JSON, selftest
  internal/config    account model, env/file loading, secret redaction
  internal/mail      IMAP transport, MIME parsing, (phase 4) SMTP
  internal/testmail  in-process fake IMAP server for tests and --demo
```

Rules that keep the layers honest:

* `internal/cli` never speaks IMAP itself; it drives `internal/mail` and
  formats the result. Tables are byte-level aligned with CJK-aware width.
* `internal/mail` never prints to stdout. It returns typed results and
  redacted errors; presentation is the CLI's job.
* `internal/testmail` depends only on the upstream `imapserver` packages. It
  is imported by tests and by `--demo`, so the whole chain is exercised in CI
  without a real mailbox.

## Mail source resolution

The CLI can talk to a real account or to the fake server. Resolution order for
any `dmail cli` subcommand:

1. `--demo` — always use the in-process fake server.
2. `--real` — require `DUXMAIL_EMAIL`/`DUXMAIL_PASSWORD`; any failure is fatal
   and prints the full provider hint.
3. No credentials configured — use the fake server and say so.
4. Credentials configured but rejected — print a one-line redacted reason,
   then fall back to the fake server and exit `0`.

Case 4 is deliberate: a broken test account must not make `make check` red.
Data provenance is always visible, both in the table (`#` comment lines) and
in JSON (`"source": "env" | "demo"`).

## Credentials

Phase 1 reads credentials from the environment only. Phase 2 adds
`~/.config/dux-mail/config.toml` plus a Secret Service chain with a `0600`
file fallback.

Nothing in the tree, in logs, or in JSON output contains a password:

* `config.RedactEmail` masks the local part (`b***@domain`).
* `config.MaskSecrets` scrubs secrets out of provider error strings.
* `config.RedactSecret` reports only a length when a secret must be described.
* `--json` marshals `Account.Password` as `json:"-"`.

## Fake server

`internal/testmail` starts an `imapserver` on `127.0.0.1:0` backed by
`imapmemserver`, seeded with four messages covering the cases the client must
survive: UTF-8 encoded headers, a plain-text body, an attachment, an HTML-only
body, and an older message that must sort last. `StartTLS` exercises the
implicit-TLS path with a throwaway self-signed certificate.

`dmail selftest` runs the same chain as the integration tests and prints a
pass/fail table; it is the fastest way to confirm a build is healthy.

```sh
make selftest     # dial -> login -> SELECT -> FETCH -> MIME, against the fake server
make demo         # the CLI against the fake server
```

## Reading messages without side effects

`FetchMessage` uses `BODY.PEEK[]`, so opening a message does not set `\Seen`.
Marking read is an explicit `STORE` (`Client.MarkSeen`), which phase 3 wires to
a UI action rather than to mere viewing.

## Listing semantics

`--limit N` means "the N newest messages by `Date`", not "the last N sequence
numbers". The two disagree when mail is imported or a sender's clock is wrong,
so `List` fetches a window (4x the limit, at least 50 messages), sorts by date
descending with UID as tie-break, then truncates.
