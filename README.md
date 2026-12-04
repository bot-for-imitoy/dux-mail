# dux-mail

> **⚠️ 本项目已归档，后续开发见 [arqueon/dux-mail](https://github.com/arqueon/dux-mail)。**
> **This repo is archived; development continues at [arqueon/dux-mail](https://github.com/arqueon/dux-mail).**
>
> 归档于 2026-12-04。归档前已推送全部历史，含 0.2.0（M3 视觉改造，5 个提交）；默认分支已由 `main`（仅一份 LICENSE 占位提交）调整为 `master`，完整历史在 `master`。v0.1.0 的 release 资产仍可下载。
>
> Archived on 2026-12-04. All history was pushed before archiving, including 0.2.0 (the M3 visual overhaul, 5 commits). The default branch was changed from `main` (a LICENSE placeholder only) to `master`, where the full history lives. The v0.1.0 release asset remains downloadable.

A mail client for the Dux Shell (DMS) desktop, in the style of dux-files and
dux-calendar. One binary, `dmail`, with a headless CLI, a daemon, and a QML
interface.

**Status: phase 4 — CLI, daemon, IPC, credential store, QML interface, sending.**
Drafts and folder management arrive later; see `docs/ARCH.md` for the layering
and `docs/IPC.md` for the socket protocol.

## Build

```sh
make check      # gofmt + vet + Go tests + QML tests (this is what CI runs)
make build      # -> bin/dmail   (build output lives in bin/, never in the repo root)
make selftest   # end-to-end, including a real daemon over the socket
make qml-test   # QML unit and pixel tests under xvfb
```

The QML tests need `qt6-declarative` (for `qmltestrunner`) and `xvfb-run`; they
skip nothing silently — `make qml-test` fails loudly if the runner is missing.

Build artifacts go to **`bin/`** only. Keep the repository root free of
binaries: a stale root-level `dmail` is the fastest way to test the wrong
build and draw the wrong conclusion. `make clean` removes `bin/`.

Requires Go 1.24+; developed against Go 1.27. No CGO, no Qt for the CLI.

## Try it without an account

The CLI ships with an in-process fake IMAP server, so nothing needs network
access or credentials:

```console
$ ./bin/dmail cli inbox --limit 5 --demo
# using the built-in fake IMAP server (no network, no credentials)
INBOX — 4 message(s) total, showing 4
#   UID     FROM               DATE         SUBJECT
1*  3       王五               2025-11-30   HTML only message
2*  2       李四               2025-11-30   带附件的邮件
3*  1       张三               2025-11-30   测试邮件一
4*  4       bot                2025-11-21   最旧的一封
```

```console
$ ./bin/dmail selftest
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

## The interface

```console
$ ./bin/dmail ui                 # real account (daemon preferred)
$ ./bin/dmail ui --demo          # built-in fixture, no account needed
$ ./bin/dmail ui --print         # write the snapshot and exit
```

Four pages: **Inbox**, **Message**, **Compose**, **Accounts**. The window is plain
`QtQuick` + `QtQuick.Layouts` over a thin `DuxTheme` singleton, so dux-qt-base
can restyle it without touching any page. With no daemon, no account, or no
snapshot, every page still renders an explicit explanation instead of a blank
window.

A demo render is checked in at `docs/screenshots/inbox-demo.png`; the pixel
checks that guard it are described in `docs/ARCH.md`.

## Daemon and IPC

```console
$ ./bin/dmail daemon --background     # fork, wait until the socket answers
daemon started (pid 50880)
socket: /run/user/1000/dux-mail/sock
log:    /tmp/dmail-daemon.log

$ ./bin/dmail cli inbox --limit 3     # served over the socket
# connected through the dmail daemon
INBOX — 4 message(s) total, showing 3

$ ./bin/dmail status             # pid, uptime, accounts, credential backend
$ ./bin/dmail daemon stop
```

With no daemon running, `dmail cli` connects straight to the IMAP server and
says so; use `--direct` to skip the daemon deliberately. The socket lives at
`$XDG_RUNTIME_DIR/dux-mail/sock`, mode `0600`. The wire protocol — versioned
requests and responses, structured error codes, per-method examples — is in
[`docs/IPC.md`](docs/IPC.md).

## Sending

Sending is guarded by an allowlist and requires explicit confirmation.

```console
$ ./bin/dmail cli send --to you@example.com --subject "hello" --body "hi" --dry-run
About to send:
  from:        you@example.com
  to:          you@example.com
  subject:     hello
  attachments: 0
  size:        2 B
  allowlist (built-in default): you@example.com

--- dry run: message that would be sent ---
Date: ...
Subject: hello
...
--- end of message (nothing was sent) ---
```

* **Allowlist.** Only `bot@imitoy.top` by default. Any other recipient is
  refused with an error naming the address. Override with
  `DUXMAIL_SEND_ALLOWLIST=a@x,b@y`; set it empty to disable sending entirely.
* **`--dry-run`.** Prints the exact bytes that would be sent, without opening
  an SMTP connection. It needs **no** confirmation: previewing is a safe
  action, and requiring `--yes` to see the message would train people to type
  `--yes` reflexively.
* **`--yes`.** Required only for real delivery. Without it (and without
  `--dry-run`), `send` prints the summary and refuses with exit code 5;
  nothing is transmitted.
* **Attachments.** `--attach file1.pdf --attach file2.png` (repeatable, comma
  separated). Bodies may also come from `--body-file`, or `-` for stdin.

The same three rules are enforced over IPC
([`docs/IPC.md`](docs/IPC.md#send)); the daemon returns `not_confirmed` or
`send_forbidden` rather than trusting a client.

## Accounts and credentials

Accounts live in `~/.config/dux-mail/config.toml` (never containing a
password):

```toml
[general]
default_account = "you@example.com"
poll_interval = 60

[[accounts]]
email = "you@example.com"
```

Store a password with either backend:

```console
$ printf '%s' "$APP_PASSWORD" | ./bin/dmail accounts set-password you@example.com --stdin
$ ./bin/dmail accounts list
$ ./bin/dmail status      # shows which backend is in use
```

dmail uses the system keyring when it is reachable. Otherwise it falls back to
`~/.config/dux-mail/credentials`, mode `0600` — **unencrypted**, and announced
loudly in both the daemon log and `dmail status`. See the risk note in
[`docs/ARCH.md`](docs/ARCH.md#the-downgrade-is-loud-by-design).

## Using a real account

Credentials are read from the environment, never from the command line. Source
them from a `0600` file so no password ends up in your shell history or in a
process listing:

```sh
# ~/.config/dux-mail/imap-test.env, mode 0600, never committed
#   DUXMAIL_TEST_EMAIL=you@example.com
#   DUXMAIL_TEST_PASSWORD=...              # prefer a client-specific password
#   DUXMAIL_TEST_IMAP_HOST=imap.qiye.aliyun.com
#   DUXMAIL_TEST_IMAP_PORT=993
set -a; . ~/.config/dux-mail/imap-test.env; set +a
export DUXMAIL_EMAIL="$DUXMAIL_TEST_EMAIL"
export DUXMAIL_PASSWORD="$DUXMAIL_TEST_PASSWORD"
export DUXMAIL_IMAP_HOST="$DUXMAIL_TEST_IMAP_HOST"
export DUXMAIL_IMAP_PORT="$DUXMAIL_TEST_IMAP_PORT"

./bin/dmail cli inbox --limit 5 --real      # --real: fail loudly, never fall back
./bin/dmail cli unseen --real               # unread count, no side effects
./bin/dmail cli message <uid> --real        # body; does not mark the mail read
./bin/dmail cli inbox --limit 5 --json      # same data as JSON
```

Reading never marks a message read. That is a separate, explicit action:

```sh
./bin/dmail cli flag <uid> --seen --real    # mark read
./bin/dmail cli flag <uid> --unread --real  # mark unread again
```

Verified against a live Alibaba enterprise mailbox: `SELECT INBOX` reported 109
messages, summaries and MIME bodies parse correctly, and the unread count is
unchanged by a body fetch. Details in
[`docs/ARCH.md`](docs/ARCH.md#verified-against-a-real-account).

Optional overrides: `DUXMAIL_IMAP_HOST`, `DUXMAIL_IMAP_PORT`,
`DUXMAIL_IMAP_SECURITY` (`ssl`|`starttls`|`none`), `DUXMAIL_SMTP_HOST`,
`DUXMAIL_SMTP_PORT`. `DUXMAIL_TLS_INSECURE=1` disables certificate
verification and is meant for local test servers only.

If the provider rejects the credentials, the CLI prints a one-line redacted
reason and continues against the fake server, exiting `0`. Use `--real` to
make that failure fatal and print the full provider hint — which is what you
want when diagnosing a real account.

### Alibaba enterprise mail (Qiye/Alimail)

Defaults target `imap.qiye.aliyun.com:993` and `smtp.qiye.aliyun.com:465`, both
implicit TLS. Login failures there are usually account-side, not client-side:
IMAP/SMTP must be enabled in the webmail settings, and third-party clients
generally need a dedicated client password rather than the account password.
Check the webmail UI before retrying — repeated failures can lock the account.

## Packaging (Arch)

The repository ships its own `PKGBUILD` under `packaging/`. The package builds
from a release tarball generated from the git tree, so only committed files can
ship:

```
make dist                 # dist/dux-mail-<version>.tar.gz (git archive)
make pkg                  # stage the tarball in packaging/ and run makepkg
make pkg MAKEPKG_FLAGS=--nodeps   # build before dux-qt-base is installed
cd packaging && makepkg --printsrcinfo > .SRCINFO
```

The packaged binary links the dux-qt-base runtime in-process (`-tags duxqt`).
A build without that tag has no dependency on the library and uses `qml6`
instead:

```
make build TAGS=duxqt     # in-process dux-qt-base runtime
make build                # portable: qml6 fallback, no libdux-qt-base
make check-duxqt          # vet + tests with the tag
```

`pkgver` is pinned to the program version: the binary is built with
`-X duxmail/internal/version.Version=$pkgver`, and a test fails if
`packaging/PKGBUILD` and `internal/version` disagree.

The installed layout is `/usr/bin/dmail` plus `/usr/share/dux-mail/qml`;
QML stays in the data directory so a theme or page change is a file update, not
a rebuild. `dmail ui` searches `$XDG_DATA_DIRS/dux-mail/qml` first (default
`/usr/local/share:/usr/share`) and only then the directory next to the binary or
the current checkout.

Runtime dependencies: `dux-qt-base` (Quickshell 0.4.75 as a shared library; the
`duxqt` build calls `dqb_main` in-process, on the main thread) or
`qt6-declarative` for the `qml6` fallback. The desktop entry uses
`Exec=dmail ui`.

### Choosing the renderer

`dmail ui --renderer=<mode>` selects the QML runtime explicitly:

```
--renderer=auto     # default: duxqt, then an external host, then qml6
--renderer=duxqt    # in-process dux-qt-base; fails if the binary was built without -tags duxqt
--renderer=qml6     # force the plain qml6 runtime
--renderer=host     # force an external dux-qt-base/qs host
```

The startup banner states which runtime was used and why:
`ui: renderer=duxqt (forced) · dux-qt-base 0.4.75 (v0.4.75)`. `auto` never fails
while some runtime exists; every forced mode fails loudly instead of falling
back, so a renderer problem cannot hide behind a silent substitution.

Why it exists: A/B rendering problems (same QML, two renderers, difference is
the renderer), headless tests on machines without `dux-qt-base`
(`--renderer=qml6`), and future backends without changing the command line.

### Theme (matugen)

`dmail ui` applies a palette from `$XDG_CONFIG_HOME/dux-mail/theme.json`
(or `--theme FILE`). The template shipped at
`/usr/share/dux-mail/matugen/theme.json` maps Material You roles onto DuxTheme;
generate it with matugen, for example:

```
matugen color hex '#7aa2f7' --config ~/.config/matugen/dux-mail.toml
```

with a config entry pointing `input_path` at the installed template and
`output_path` at `~/.config/dux-mail/theme.json`. Only hex colours are applied;
unknown keys and bad values are ignored, and the shipped defaults remain the
fallback.

## Commands

```
dmail cli inbox     [--limit N] [--mailbox NAME] [--unseen] [--json]
                    [--demo | --real | --direct]
dmail cli message   <uid> [--mailbox NAME] [--json] [--demo|--real|--direct]
dmail cli mailboxes [--json] [--demo|--real|--direct]   bare names
dmail cli folders   [--json] [--refresh] [--demo|--real|--direct]
                    names + roles + counts (RFC 6154, name fallback)
dmail cli folder-create NAME [--dry-run]
dmail cli folder-rename FROM TO [--dry-run]
dmail cli folder-delete NAME [--dry-run] [--yes]
dmail status        [--json]    daemon state, credential backend, accounts
dmail accounts      [list] [--json]
dmail cli unseen    [--mailbox NAME] [--json]    unread count (STATUS, cheap)
dmail cli flag      <uid> --seen|--unread        explicit \Seen change
dmail cli send      --to ADDR --subject S --body TEXT [--attach F]
                    [--dry-run] [--yes]          send (allowlisted only)
dmail draft save    --subject S --body TEXT [--to ADDR] [--uid N]
                    [--dry-run] [--yes]          draft via IMAP APPEND
dmail attachment download --uid N --part N [--dest DIR]
                    [--dry-run] [--yes]          stream a MIME part to disk
dmail accounts      set-password <email> --stdin
dmail daemon        [--background] [--socket PATH] [--config PATH]
dmail daemon status | stop
dmail selftest      [--json] [--no-ipc]
dmail version
```

Mail source resolution: `--demo` → `--direct` → running daemon → direct
connection → fake server. `--real` makes every failure fatal and prints the
full provider hint.

Attachments land in `<dest>/<message-id-hash>/<sanitised name>`. Names are
sanitised (no separators, no `..`, 200-byte cap), files are written with
`O_EXCL|O_NOFOLLOW` at `0600` via a temporary file and an atomic rename, and an
existing file or symlink is never replaced — a `-1` suffix is used instead.
The 50 MiB cap aborts and cleans up. `--dry-run` prints the plan and target
path; `--yes` is required to write.

Saving a draft (`dmail draft save`) never uses SMTP: it APPENDs the message to
the drafts mailbox with exactly the `\Draft` flag (never `\Seen`), appends the
new copy before removing the old one, and needs `--yes` to store anything.
`--dry-run` prints the IMAP commands and the rendered message.

Folder changes (`folder-create`, `folder-rename`, `folder-delete`) need the
daemon: it owns the per-account folder cache and the post-rename UIDVALIDITY
check. `INBOX` is never renamed or deleted (RFC 7044). Deleting a folder that
still holds mail needs `--yes`; `--dry-run` prints the exact IMAP commands and
how many messages would be lost.

Exit codes: `0` ok, `1` runtime error, `2` usage error, `3` credentials
unavailable.

## Security notes

Passwords are never written to the tree, to logs, or to JSON output. Errors are
scrubbed before printing, addresses are masked as `b***@domain`, and `.env`
files are git-ignored. See `docs/ARCH.md` for the full set of rules.

## Layout

```
cmd/dmail             entry point and dispatch
internal/cli          CLI presentation, source resolution, status, selftest
internal/daemoncmd    `dmail daemon` subcommands
internal/daemon       sessions, polling, request handling
internal/ipc          protocol types, socket server and client
internal/config       accounts, config.toml, credential store, redaction
internal/mail         IMAP transport and MIME parsing
internal/testmail     in-process fake IMAP server
docs/                 ARCH.md (layering), IPC.md (protocol)
```

## Visual specification (Material You)

The UI follows M3 structurally, not just in colour:

- **Roles, not one-off colours.** `DuxTheme` exposes the M3 semantic palette
  (`primary`, `surfaceContainerLow…Highest`, `outline`, `error`, …). The
  contrast roles live in the `m3` namespace — `DuxTheme.m3.onSurface` — because
  QML reserves the `onX` spelling for signal handlers. Old flat names
  (`background`, `accent`, `text`, `border`) remain as read-only aliases.
- **Container levels instead of borders.** Five `surfaceContainer*` steps
  express hierarchy: a toolbar is `surfaceContainerLow`, an unread row one step
  higher, a selected row `secondaryContainer`. There is no 1px border anywhere;
  the only hairline left is the text field's state indicator, inset to follow
  its 12dp radius.
- **Shape.** 4/8/12/16/28 (`cornerExtraSmall…ExtraLarge`); list rows and inputs
  12, cards and panels 16–28, buttons fully rounded (`pillRadius`).
- **Type scale.** `titleLarge 22/500`, `titleMedium 16/500`, `bodyLarge 16/400`,
  `bodyMedium 14/400`, `labelLarge 14/500`, `labelSmall 11/500`.
- **4dp grid.** Spacing is only 4/8/12/16/24/32; list rows are at least 56dp with
  16dp horizontal padding.
- **Elevation.** `elevation` 0–3 maps to container levels plus optional shadow
  opacity; 0 (the default) means "no shadow, tint only", which is what makes it
  read as DMS rather than a generic dark theme.

The palette still comes from matugen (`packaging/matugen/theme.json`, which now
emits M3 roles and keeps the legacy keys), and no page or component hardcodes a
colour — that is enforced by a test.

## License

dux-mail is licensed under **LGPL-3.0-only**, matching the upstream
`dux-qt-base` runtime it links when built with `-tags duxqt`. LGPL-3.0 is an
additional permission layered on GPL-3.0, so both texts ship:
`/usr/share/licenses/dux-mail/LICENSE` (LGPL-3.0) and
`/usr/share/licenses/dux-mail/LICENSE-GPL` (GPL-3.0).
