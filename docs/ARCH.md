# dux-mail architecture

`dux-mail` ships one binary, `dmail`, with three entry points that share the
same `internal/` packages:

| Subcommand | Purpose | GUI deps |
|---|---|---|
| `dmail cli` | headless mail access for scripts and terminals | none |
| `dmail daemon` | long-lived IMAP/SMTP + cache + IPC server (phase 2) | none |
| `dmail status` | daemon state, credential backend, accounts | none |
| `dmail ui` | QML front end, loaded by dux-qt-base (phase 3) | Qt6/qml |

## Layers

```
cmd/dmail             argument parsing and subcommand dispatch
  internal/cli        CLI presentation: table rendering, JSON, selftest, status
  internal/daemoncmd  `dmail daemon` (run/background/status/stop)
  internal/daemon     sessions, polling, IPC request handling
  internal/ipc        protocol types, Unix-socket server and client
  internal/config     accounts, config.toml, credential store, redaction
  internal/mail       IMAP transport, MIME parsing, (phase 4) SMTP
  internal/testmail   in-process fake IMAP server for tests and --demo
```

Rules that keep the layers honest:

* `internal/cli` never speaks IMAP itself; it drives `internal/mail` and
  formats the result. Tables are byte-level aligned with CJK-aware width.
* `internal/mail` never prints to stdout. It returns typed results and
  redacted errors; presentation is the CLI's job.
* `internal/testmail` depends only on the upstream `imapserver` packages. It
  is imported by tests and by `--demo`, so the whole chain is exercised in CI
  without a real mailbox.
* `internal/ipc` knows nothing about mail: it moves JSON between a socket and a
  `Handler`. The daemon supplies the handler; the CLI supplies the client.
* `internal/daemon` never prints to stdout. It logs lifecycle events to its
  logger and returns structured `ipc.Error` values.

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

## Configuration and credentials

Accounts come from `~/.config/dux-mail/config.toml` (honouring
`XDG_CONFIG_HOME`), which never contains a password:

```toml
[general]
default_account = "bot@example.com"
poll_interval = 60

[[accounts]]
name = "work"
email = "bot@example.com"
imap_host = "imap.qiye.aliyun.com"
imap_port = 993
imap_security = "ssl"      # ssl | starttls | none
smtp_host = "smtp.qiye.aliyun.com"
smtp_port = 465
smtp_security = "ssl"
```

Resolution order for the active account: an explicit `--account` key, then
`DUXMAIL_EMAIL`, then `general.default_account`, then the first account.

### Credential store selection

1. `DUXMAIL_PASSWORD` in the environment, if set.
2. The system keyring, reached through `secret-tool`, **but only if a probe
   answers within 4 seconds.** A locked or bus-less keyring is detected at
   startup instead of at the first login.
3. The plain file `~/.config/dux-mail/credentials`, mode `0600`.

`DUXMAIL_CREDENTIAL_BACKEND=file|keyring` pins a backend explicitly, which is
what the tests use to stay hermetic.

### The downgrade is loud, by design

Falling back to the file is never silent. When the keyring is unavailable:

* the daemon log prints four `WARNING:` lines on every start, naming the file
  path and the reason the keyring was rejected;
* `dmail status` prints a `WARNING: passwords are NOT in the system keyring`
  block with the same path and reason, whether or not the daemon is running;
* `dmail accounts set-password` repeats the warning after a write;
* the IPC `status` payload carries `credential_secure: false` plus
  `credential_warning`, so a GUI cannot accidentally imply otherwise.

**Risk.** The file is protected only by filesystem permissions. Anyone who can
read it — the owning user, root, a backup tool, a misconfigured sync client —
reads the passwords in plain text. It is strictly weaker than the keyring. Use
it only on a single-user machine with full-disk encryption, and prefer a
revocable client-specific password over an account password.

The reader refuses a credential file whose mode is looser than `0600` rather
than silently trusting it.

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
make build        # -> bin/dmail
make selftest     # dial -> login -> SELECT -> FETCH -> MIME, plus a real daemon over the socket
make demo         # the CLI against the fake server
```

Build output goes to `bin/` only; the repository root must not contain a
binary, because a stale `./dmail` there silently becomes the thing under test.

## Daemon and IPC

`dmail daemon` holds one IMAP connection per account, answers IPC requests, and
polls INBOX for new mail. Connections are reused; a dropped connection is
re-established once, transparently, before a request fails.

The protocol is documented in `docs/IPC.md`. Two properties matter for
robustness:

* Every request and response carries `"v": 1`. A mismatch is a structured
  `version_mismatch` error, not a disconnect.
* Unknown methods, malformed JSON, and invalid params all return structured
  errors and leave the connection usable.

`internal/ipc.Client` opens one connection per call. That is what makes eight
concurrent CLI invocations independent: no multiplexing, no shared reader, no
chance of one response being delivered to the wrong caller.

Shutdown is requested over IPC (`dmail daemon stop`) or by SIGINT/SIGTERM; the
socket file is removed on exit. A second daemon refuses to start if the socket
is already answering, and a stale socket left by a crash is replaced.

## Folder management (phase 5)

Folders are the first part of dux-mail that *changes* the server rather than
reading it, so the design is deliberately conservative.

**Roles come from the server, then from names, then from you.** `LIST "" "*"`
with `RETURN (SPECIAL-USE)` is used when the server advertises RFC 6154;
otherwise a localised-name table (`Drafts`, `草稿箱`, `草稿`, `已发送邮件`, …)
resolves the role. `config.toml` can override either:

```toml
[folders."bot@example.test"]
drafts = "Entwürfe"     # hand-editable; wins over the name fallback
sent   = "Gesendet"

[folders."bot@example.test".mailboxes.INBOX]
uid_validity = 1728000001
messages = 4
```

Server-advertised roles are pinned in the cache; name-derived ones are
recomputed on every call, so a provider that starts advertising `\Drafts` is
picked up without editing anything. When the server is unreachable the cached
list is served with `cached: true` and a warning; `folders.list` with
`refresh: true` refuses to do that.

**A rename is not atomic, so it is treated as a cache-invalidating event.**
IMAP `RENAME` need not preserve `UIDVALIDITY`, and a half-completed rename can
leave the source name gone. The daemon therefore does
`STATUS from` → `RENAME` → `LIST "" "*"` → `STATUS to`, compares the two
`UIDVALIDITY` values, and drops the cached UIDs for that mailbox when they
differ (or when either is unknown). Unknown counts as changed: losing a cache
is cheap, showing stale UIDs is not. The IMAP session is dropped as well, so
the next `SELECT` cannot inherit state that referred to the old name.

**`INBOX` is refused, not confirmed.** It has special semantics (RFC 7044) and
no client expects it to vanish; neither `--yes` nor a `confirmed` flag can make
the rename or delete safe, so both return `conflict`.

**Deleting mail takes two steps.** A mailbox whose `MESSAGES` is non-zero is
refused unless `confirmed: true`, and `--dry-run` always prints the exact IMAP
command sequence *and* how many messages would be lost. The QML page mirrors
this: the delete button opens a confirmation dialog, keeps the page `busy`
until answered, and shows the command it would run. `INBOX` has no delete
button at all.

**One mutation at a time per account.** Two concurrent renames on one IMAP
connection would interleave their responses, so the daemon serialises folder
mutations and answers `conflict` for the second.

Folder changes are daemon-only (`dmail cli folder-*` says so when no daemon is
running): the cache, the UIDVALIDITY comparison and the serialisation all live
in the daemon, and a direct connection would silently lose all three.

## Drafts (phase 5)

Saving a draft is the first write path that touches a user's own text, so the
order of operations matters more than the feature.

**Drafts and sending are separate paths.** `draft.save` uses IMAP `APPEND`;
`send` uses SMTP. They share no code beyond the account resolver. The SMTP
guard rails (allowlist, `--dry-run`, `--yes`) therefore cannot be bypassed by
saving a draft, and a draft save cannot accidentally deliver mail.

**The message is plain text, written with go-message.**
`From/To/Cc/Subject/Date/Message-ID` go through go-message's RFC 2047 encoder,
so a Chinese subject becomes encoded-words instead of raw UTF-8. The body is a
single `text/plain; charset=utf-8` part, quoted-printable, which round-trips
through go-message's parser with the exact text the user typed.

**Exactly `\Draft`, never `\Seen`.** APPEND is called with one flag. A `\Seen`
draft is indistinguishable from a sent message in most webmail views, which is
precisely the wrong impression to give.

**Append, then remove.** Replacing a draft appends the new copy, confirms it,
and only then deletes the old UID (or every copy with the same `Message-ID`).
The reverse order would delete the old text before the new text exists, so a
crash or a failed APPEND would lose the draft. With this order, a failed
removal leaves an extra draft: recoverable, visible in the mailbox, and called
out in the response's `warning` (the fake server can inject an EXPUNGE failure,
and a test asserts exactly this).

**Identity has two forms.** UIDPLUS gives `APPENDUID`, so `(uidvalidity, uid)`
identifies the copy. Servers without UIDPLUS are handled by a stable
`Message-ID`: the daemon searches `HEADER Message-ID` to find older copies, and
also rewrites the local pointer. The pointer itself (`config.toml` under
`[drafts."account"]`) is advisory: if writing it fails after a successful
APPEND, the response sets `reconcile: true` and the next save repairs itself by
Message-ID.

**Confirmation.** Storing a draft requires `confirmed`, mirroring sending. A
dry run needs none and returns both the command plan and the rendered message,
so `dmail draft save --dry-run` is a real preview rather than a summary.

## Attachment download (phase 5)

An attachment arrives with a name chosen by whoever sent it, so every step
treats it as hostile input.

**The name is data, never a path.** `attach.SanitizeName` applies NFKC, replaces
separators/NUL/control characters, collapses `..`, trims dots and spaces, and
truncates on a rune boundary to 200 bytes; a name that cannot be salvaged
becomes `attachment-<part>.<ext>`. `..` cannot survive the pipeline, and the
result is always a single path component.

**The destination is verified twice.** Files land in
`<dest>/<sha256(Message-ID)[:16]>/<name>`. The per-message directory is created
`0700` and then resolved with `EvalSymlinks`: if the destination or that
directory resolves outside the requested root (a symlinked directory), the
download is refused instead of followed. The final path is `Clean`ed and
checked against the root once more. The hash keeps two different messages with
the same file name apart, which is why a per-message directory is used rather
than a flat one.

**Nothing is ever overwritten.** Names are claimed with
`O_CREAT|O_EXCL|O_NOFOLLOW` at `0600`, so an existing file or symlink counts as
taken and the download becomes `name-1.ext`. `commit` writes to a temporary file
in the same directory, `fsync`s it, and `rename`s it into place; there is no
window in which a half-written file appears under the final name, and `rename`
replaces a directory entry rather than following a symlink planted at it.

**Bounded and cancellable.** The stream is decoded (base64/quoted-printable) as
it arrives and counted; exceeding the 50 MiB cap aborts mid-transfer, returns
`too_large`, and removes both the temporary file and the reserved name. An
aborted or failed download leaves the directory as it was.

**Observable progress.** Events are throttled to one percent step, so a UI can
show a bar without the socket carrying a message per 32 KiB. The final
`attachment.done` carries the path, size and SHA-256, which is what lets a
caller verify the file independently — the selftest does exactly that.

## Packaging and runtime layout

The package is a single binary plus data:

```
/usr/bin/dmail
/usr/share/dux-mail/qml/{Main.qml,DuxTheme.qml,components,models,pages}
/usr/share/applications/dux-mail.desktop
/usr/share/licenses/dux-mail/LICENSE
```

QML is **not embedded** in the binary. `uicmd` resolves the entry point in this
order: `DUXMAIL_QML`, then `$XDG_DATA_DIRS/dux-mail/qml/Main.qml` (default
`/usr/local/share:/usr/share`), then next to the executable, then the current
directory. The installed package therefore finds its pages from any working
directory, and a theme or page change is a file update — no rebuild, no
reinstall of the binary.

The build is hardened rather than left as a plain static Go binary:
`-buildmode=pie`, external linking with full RELRO (`-z relro -z now`), and
`-tags netgo,osusergo` so DNS and user lookups stay in pure Go (with cgo on,
the linker pulls in `libresolv`, which glibc has already merged into libc and
which namcap reports as unused). The version is injected with
`-X duxmail/internal/version.Version=$pkgver`, so `dmail --version` always
matches the package version; a test enforces that `packaging/PKGBUILD` and the
source agree.

`make dist` produces the tarball with `git archive`, so only committed files
ship; `make pkg` stages it next to the PKGBUILD and runs `makepkg`. The
checksum is `SKIP` on purpose: the tarball is generated from the same tree and
changes with every commit rather than being downloaded.

## Real-machine rendering (phase 5 verification)

The installed package can run the real `dux-qt-base` runtime, not only the
fallback `qml6`.

**dux-qt-base is a library, not a program.** The AUR package `dux-qt-base
0.4.75` installs `libdux-qt-base.so.0.4.75`, headers, a pkg-config file and the
Quickshell QML modules under `/usr/share/dux-qt-base/qml`; it contains **no
executable**. Its contract is a C entry point:

```c
/* Runs the quickshell command line (same argv contract as the qs binary,
 * argv[0] included) and returns its exit code. Call once per process from
 * the main thread. */
DQB_EXPORT int dqb_main(int argc, char** argv);
```

**The bridge is opt-in via a build tag.** `internal/uicmd/duxqt_cgo.go` carries
`//go:build duxqt`, links with `#cgo pkg-config: dux-qt-base`, and exposes
`duxQtInfo()` (via `dqb_version` / `dqb_git_revision`) plus `runDuxQt(argv)`.
The companion `duxqt_stub.go` (`//go:build !duxqt`) returns "not linked", so a
default `go build ./cmd/dmail` has **no dependency on the library** and falls
back to `qml6`. `make check-duxqt`, `make build TAGS=duxqt` and the PKGBUILD's
`_with_duxqt=1` toggle cover the linked variant; `_with_duxqt=0` builds the
portable one.

**Launch chain.** `DUXMAIL_QML` (explicit) → in-process `duxqt` (if built with
the tag) → an external host named `dux-qt-base` or `qs` (dux-shell, or the
quickshell package) → `qml6`. Each rung is optional and independently tested:
the packaged build needs none of the executables above because it links the
library, while a default `go build` uses the host if present and otherwise
`qml6`.

**Why `--renderer` exists.** The launch chain is convenient but opaque: when a
window looks wrong it is hard to tell whether the QML, the theme, or the runtime
drew it. `--renderer` makes the choice explicit and visible:

| Mode | Behaviour |
|---|---|
| `auto` (default) | duxqt → external host → qml6, first available wins |
| `duxqt` | in-process runtime only; a build without `-tags duxqt` fails with that instruction |
| `qml6` | the plain qml runtime, even when dux-qt-base is available |
| `host` | an external dux-qt-base/qs host only, naming what was searched |

Forced modes never fall back: an unavailable renderer is an error, not a
substitution. That is what makes A/B debugging meaningful (same QML, same
snapshot, two renderers ⇒ the difference is the renderer) and lets a machine
without dux-qt-base run the UI headless with `--renderer=qml6`. A future backend
is one more mode, not a new command line. The banner
`ui: renderer=<kind> (auto|forced) · <detail>` always states which path ran.

**Main-thread requirement.** `dqb_main` must run on the process's main thread,
while a Go goroutine may migrate between OS threads. `main.main` calls
`runtime.LockOSThread()` before anything else, and `runDuxQt` locks again around
the call. The event loop blocks until the window closes; `dmail ui` returns the
runtime's exit code.

**Measured argv contract** (`qs` CLI):

```text
dmail -p /run/user/1000/dux-mail/qml/ui-config.qml
```

`argv[0]` is present as required, the config path comes via `-p`, and there are
no extra arguments: Quickshell rejects unknown ones. The config is generated per
launch because Quickshell only imports QML from inside its config folder and
refuses bare absolute paths, so the installed tree is staged beside the
snapshot:

```qml
import QtQuick
import "."
Main { snapshotPath: "/run/user/1000/dux-mail/ui.json" }
```

`Main.qml` exposes `snapshotPath` for this. `dqb_version()` reports
`0.4.75`, `dqb_git_revision()` reports `v0.4.75`, and `dmail ui` prints both.

**Theme hook (matugen).** The palette travels with the snapshot: `dmail ui`
reads `$XDG_CONFIG_HOME/dux-mail/theme.json` (or `--theme FILE`), keeps only
valid hex colours, and stores them in `snapshot.theme`; `MailStore.theme`
exposes it and `DuxTheme.applyPalette()` assigns it. Pages contain no colours.
The template `packaging/matugen/theme.json` (installed as
`/usr/share/dux-mail/matugen/theme.json`) maps Material roles onto DuxTheme.

**Measured results** (1024x768 Xvfb, window 900x600 at 0,0, demo snapshot):

| Check | Result |
|---|---|
| QML entry point | `ui: rendering /usr/share/dux-mail/qml/Main.qml with dux-qt-base 0.4.75 (v0.4.75)` |
| dux-qt-base (in-process) vs qml6, same X server | 55 differing pixels of 540,000 (**0.010%**), RMSE 2.63/65535 (4.0e-5) |
| dux-qt-base vs offscreen `grabToImage` capture | 16,776 of 540,000 (**3.1%**), RMSE 2.47% — grayscale vs subpixel text AA in the capture path |
| Dark matugen palette | background `#121318` × 379,907 px (root 48.3%, window 70.3%), 9,971 colours |
| Light matugen palette | background `#18120B` × 379,907 px, 9,993 colours; identical region sizes |
| Palette actually applied | `#121318` ≠ DuxTheme default `#16181d`, so the colour comes from the theme file |
| Dark vs light | 540,000/540,000 pixels change colour while region sizes stay identical |
| List bands | 14–15 transitions over 600 px at x=500 in both palettes |

Runtime dependencies: `dux-qt-base` (library, for the `duxqt` build) or
`qt6-declarative` (for the `qml6` fallback), plus `glibc`. `pkgconf` is a build
dependency of the tagged build. `matugen` is optional and only generates the
theme file.

## Visual system (Material You)

The visual layer was reworked to M3 structure, not just M3 colours.

**Token layer.** `DuxTheme` carries the semantic palette, a shape scale, a type
scale, a 4dp spacing grid and elevation. Contrast roles (`onPrimary`,
`onSurface`, …) live in `DuxTheme.m3` because QML parses `onX` as the signal
handler for a property named `x`; declaring `property color onSurface` next to
`surface` fails to compile ("cannot assign a value to a signal"). The `m3`
namespace keeps the exact M3 names. Legacy names stay as read-only aliases
(`background`→`surface`, `border`→`outlineVariant`, `text`→`m3.onSurface`, …),
and `applyPalette` accepts both naming schemes so old matugen output still works.

**Layering replaces borders.** Hierarchy is expressed with the five
`surfaceContainer*` levels: window/surface at the bottom, sidebar and toolbar one
or two steps up, unread rows higher, selected rows `secondaryContainer`.
Pages and components contain no `border.*` property at all; the single hairline
left is the text field's state indicator, which is a state affordance and is
inset to follow the 12dp radius.

**Shape and type.** Corners are 4/8/12/16/28; rows and inputs 12, cards and
dialogs 16–28, buttons fully rounded (`pillRadius(height)`). Type uses
`titleLarge 22/500`, `titleMedium 16/500`, `bodyLarge 16/400`,
`bodyMedium 14/400`, `labelLarge 14/500`, `labelSmall 11/500`; list rows are
56dp with 16dp padding, and every spacing value is on the 4dp grid.

**Elevation.** `elevation` (0–3) maps to a container level and an optional
shadow opacity; 0 is the default, so the look is tint-driven like DMS. Shadows
are never used to fake depth.

**Palette pipeline.** `dmail ui` reads the theme file (matugen or hand-written),
validates hex values, ships it in the snapshot, and `DuxTheme.applyPalette`
assigns it. The matugen template now emits M3 roles (and keeps the legacy keys
for older configs). The app still hardcodes no colours: the no-hardcoded-colour
test walks every QML file except `DuxTheme.qml`.

**Verified with numbers.** A controlled before/after (same theme file, same
snapshot, offscreen 900x600): before 1,231 colours with the base surface at
70.6% of pixels; after 1,129 colours with the base surface at 27.4% and three
container levels carrying the rest (high 154,158 px, low 133,985 px, selected
87,372 px). Toolbar corner sampling shows the page surface at the corner
(`#121318`) and the container colour 12dp inside (`#1A1B20`), which is the
rounded shape working. Under dux-qt-base the same frame differs from the
offscreen grab by the usual glyph antialiasing only.

## License

dux-mail is **LGPL-3.0-only**, the same license as `dux-qt-base`, because the
packaged build links `libdux-qt-base` into the process (`-tags duxqt`). LGPL-3.0
is written as additional permissions on top of GPL-3.0, so the package ships both
texts verbatim from upstream:

```
/usr/share/licenses/dux-mail/LICENSE      # LGPL-3.0 (165 lines)
/usr/share/licenses/dux-mail/LICENSE-GPL  # GPL-3.0  (621 lines)
```

Both files are byte-identical to the ones in `/usr/share/licenses/dux-qt-base/`
(checked with sha256sum), which is the expected arrangement for an LGPL project
that reuses upstream licensing.

## The QML interface

`dmail ui` renders the window. It is a thin QML layer over a JSON snapshot that
the Go side writes; QML never speaks IMAP.

```
qml/
  DuxTheme.qml          singleton: palette, metrics, date/elide helpers
  Main.qml              window shell: sidebar + StackLayout of pages
  models/MailStore.qml  snapshot loader and the single data source
  pages/                InboxPage, MessagePage, AccountsPage
  components/           Toolbar, MailRow, EmptyState, WarningBanner, SectionHeader
  tests/                qmltestrunner cases, including pixel assertions
```

Two rules keep this layer honest:

* **Pages import only `QtQuick` and `QtQuick.Layouts`.** No Controls, no
  Quickshell types. `DuxTheme` is the only styling source; no QML file
  hardcodes a colour. An empty `make qml-test` run proves this, because a stray
  `QtQuick.Controls` import would fail to resolve in the test environment.
* **Nothing renders blank.** Every page has an explicit degraded view: no
  store, no daemon, no account, and load errors all produce an `EmptyState`
  with a reason and a next step. `test_pagesRenderWithoutAStore` instantiates a
  page with no store at all and still expects visible content.

### Snapshot contract

`dmail ui` writes `$XDG_RUNTIME_DIR/dux-mail/ui.json` with mode `0600`, then
launches the window with `--data <path>`. The document is flat and
pre-formatted:

```json
{
  "account": "you@example.com",
  "mailbox": "INBOX",
  "total": 109,
  "source": "daemon",
  "daemon_running": true,
  "credential": {
    "kind": "file",
    "secure": false,
    "warning": "credentials are stored in a local file, NOT in the keyring: ..."
  },
  "messages": [
    {"uid": 154, "subject": "...", "from_name": "...", "from_addr": "...",
     "date": "2026-11-30T18:07:44+08:00", "seen": true,
     "has_attachments": false, "size": 5795, "preview": "..."}
  ]
}
```

`error` is set instead of `messages` when mail is unavailable; the QML layer
turns it into the offline page. The snapshot never contains a password.

Qt6 blocks `XMLHttpRequest` on `file://` URLs by default, so the launcher sets
`QML_XHR_ALLOW_FILE_READ=1` for the child process. Without it every page
degrades to the offline state — which is safe, but not what a configured
machine should show.

### Rendering and verification

`make qml-test` runs `qmltestrunner` under `xvfb-run`. The suite has three
kinds of checks:

| Kind | Example |
|---|---|
| behaviour | `loadDemo()` populates 4 rows; `open(2)` selects the right message |
| structure | `findChild(page, "emptyState")` is visible exactly when offline |
| pixels | `grabImage()` samples the rendered page; a ready inbox must paint ≥5 distinct colours and the theme background must cover >5% of samples |

The pixel checks catch the failure a structural check cannot: a page that
exists, has the right children, and paints nothing. They follow the same
bivariant rule as the read-only probe above — the assertion is not "the
screenshot is not black" but "this many distinct colours, with the theme
background covering this share of samples", so a page that renders the wrong
thing fails just as loudly as one that renders nothing.

Real-account rendering was verified by generating a snapshot from the live
mailbox (109 messages, 50 rows in the snapshot) and screenshotting the window
under Xvfb: the screenshot shows 21109 distinct colours and a periodic row
banding profile, i.e. the list really drew.

A demo render is checked in at `docs/screenshots/inbox-demo.png` (900x600). It
is a development aid, not a golden image: the pixel assertions in
`qml/tests/tst_pages.qml` are what actually guard the layout.

## Sending mail

Sending is the one irreversible operation in dmail, so it is wrapped in three
independent guards. They are enforced in `internal/config.Sender` and again in
the daemon handler — the CLI and the UI are hints, not the security boundary.

### 1. The allowlist

`config.SendPolicy` defaults to **only the account owner** (`bot@imitoy.top`).
Any other recipient is refused with an error naming the address and the
override variable. `DUXMAIL_SEND_ALLOWLIST=a@x,b@y` replaces the default
entirely; setting it *empty* disables sending.

The allowlist is checked **before the account is resolved** and long before a
connection is opened, so a mistyped recipient is reported even on a machine
whose configuration is broken, and no code path — CLI, IPC, or UI — can skip
the check. The default is deliberately asymmetric: sending to yourself is
useful for end-to-end tests and harmless otherwise, whereas an accidental send
to a real third party cannot be undone.

### 2. `--yes`

`dmail cli send` prints a summary (from, to, cc, subject, attachment count,
total size, the active allowlist) and then refuses unless `--yes` is present —
*unless* `--dry-run` was given, in which case nothing is transmitted and no
confirmation is needed.
Over IPC the equivalent is `"confirmed": true`; without it the daemon returns
`not_confirmed`. Confirmation is never implied by any other flag.

### 3. `--dry-run`

`--dry-run` renders the exact bytes that would go on the wire and prints them,
without opening an SMTP connection. The rendered output is produced by the same
`Msg.WriteTo` path the real send uses, so the preview is byte-identical to the
delivery. Over IPC, `"dry_run": true` returns the message in
`message_preview` and sets `sent: false`.

`dry_run` and `confirmed` are separate fields and neither implies the other.
A dry run needs no confirmation — previewing is the point — and it can never
deliver. Confirmation is demanded only when a message would actually leave the
machine.

This distinction is enforced by `TestDryRunAlonePreviews` and
`TestSendWithoutYesRefuses`: an earlier build required `--yes` even for
`--dry-run`, which made the documented "preview without confirming" behaviour
false and pushed users into typing `--yes` just to read their own message.

### Encoding

`wneessen/go-mail` handles the wire format: RFC 2047 encoded-words for
non-ASCII subjects and display names, quoted-printable for UTF-8 bodies (so
lines stay inside the 998-octet SMTP limit), and base64 with RFC 2045 wrapping
for attachments. The tests assert all three with an *independent* parser
(`go-message`, and Python's `email` for the live check), so a self-consistent
encoding bug cannot hide behind a matching decoder.

### Credential hygiene

SMTP errors are passed through `maskSMTPError`, which removes the password and
truncates anything from an `AUTH` keyword onwards — servers sometimes echo the
rejected command, and an AUTH line contains base64 of the password. Nothing
that could help an attacker reaches a log.

### Verified against the real server

1. **Dry run + independent parse.** The rendered message was decoded with
   Python's `email` module: subject retained its CJK text, `To` was correct, the
   body kept its Chinese characters, and the attachment round-tripped with the
   right filename, MIME type and byte count.
2. **One real delivery.** A single plain-text message with subject prefix
   `[dmail test]` was sent to the owner address. It was then read back over
   IMAP: the message arrived (new UID, matching subject), and the body decoded
   correctly.
3. **Refusals.** An off-list recipient exits non-zero with the address named; a
   send without `--yes` exits non-zero with the confirmation hint; an empty
   allowlist disables sending.

### Verification log

| When | What | Outcome |
|---|---|---|
| phase 4 | 1 message, `[dmail test] roundtrip 192726`, 627 B | delivered, UID 156, read back over IMAP |
| phase 4 review | 1 message, subject `x`, 398 B, sent by the reviewer while probing flag combinations | delivered, UID 158 |

The second message is recorded here because it is a real lesson, not a
footnote: the reviewer was testing whether `--dry-run` and `--yes` were truly
independent, and the way to test a send path was *not* to send. Probing
combination semantics must happen with `--dry-run` only; a real delivery is a
one-off, deliberate act.

The instruction to the agent was "send exactly one message". The reviewer
exceeded it, and the correct response is to record it, verify the mailbox did
not grow further, and tighten the rule: **combination-semantics checks never
send.**

## Verified against a real account

The read-only IMAP path has been exercised against a live Alibaba enterprise
mailbox, not just the fake server:

| Check | Result |
|---|---|
| `SELECT INBOX` | 109 messages |
| `FETCH` summary (UID, subject, sender, date, size, flags) | correct, UTF-8 headers decode |
| `FETCH BODY.PEEK[]` + MIME parse | correct body text, 5.8 KB message |
| Unread count before/after a body fetch | unchanged |
| `LIST` mailboxes | real folder tree returned |

**Real-account IMAP verification passed, INBOX with 109 messages.** Outgoing
SMTP is reachable but is not exercised until phase 4.

Reproduce it with the credentials you already have — never paste a password
into a command line or into a file that is tracked by git:

```sh
set -a; . ~/.config/dux-mail/imap-test.env; set +a
export DUXMAIL_EMAIL="$DUXMAIL_TEST_EMAIL"
export DUXMAIL_PASSWORD="$DUXMAIL_TEST_PASSWORD"
export DUXMAIL_IMAP_HOST="$DUXMAIL_TEST_IMAP_HOST"
export DUXMAIL_IMAP_PORT="$DUXMAIL_TEST_IMAP_PORT"

dmail cli inbox --limit 3 --real      # 109 messages total
dmail cli unseen --real               # cheap STATUS-based unread count
dmail cli message <uid> --real        # body, flags untouched
```

### Verification method: make the difference observable first

The general rule this project follows, learned the hard way on this feature:

> A "nothing changed" result only proves something when a change was possible
> in the first place.

An all-read mailbox, an empty folder, an idle daemon, a cache that was never
populated — each of these makes a negative result vacuous. `0 unread before,
0 unread after` is consistent with "the read did not mark anything" and with
"the code never ran at all". The check must first *construct* the state where
the effect would be visible, confirm the probe detects it, and only then
observe that the operation leaves it untouched.

Concretely, for the read-only guarantee:

1. **Establish a baseline that can move.** Here the live mailbox had 0 unread,
   which is useless as a control.
2. **Construct the difference.** Mark one message unread, so the counter *must*
   rise if the probe works.
3. **Confirm the probe sees the difference.** `1 unread` proves the counter is
   live, not stuck at zero.
4. **Perform the operation under test.** Fetch the body of that message.
5. **Assert the difference was not destroyed.** Still `1 unread`.
6. **Restore and confirm the counter moves back.** `0 unread` after marking it
   read again, closing the loop.

```console
$ dmail cli unseen --real                        # 0 unread   (baseline)
$ dmail cli flag 150 --unread --real             # construct the difference
$ dmail cli unseen --real                        # 1 unread   (probe is live)
$ dmail cli message 150 --real                   # read the body (BODY.PEEK)
$ dmail cli unseen --real                        # 1 unread   (unchanged)
$ dmail cli flag 150 --seen --real               # restore
$ dmail cli unseen --real                        # 0 unread   (loop closed)
```

Both directions matter: rising to 1 proves the probe works, staying at 1
proves the fetch did not touch it, and returning to 0 proves the whole cycle is
a controlled experiment rather than an accident.

This pattern applies to every future "no side effects" claim:

| Claim | Bivariant experiment |
|---|---|
| Fetching does not set `\Seen` | toggle unread → fetch → count unchanged |
| The cache does not lose mail | seed N, drop entry, re-read, count back to N |
| Sending does not delete the draft | create draft, send, draft still present |
| IMAP flag changes are idempotent | set twice, observe one flag |

The unit tests mirror this: `TestUnseenCountReflectsStore` asserts the counter
rises *and* falls around a `STORE`, so a broken counter fails the test instead
of silently passing an "unchanged" assertion.

`dmail cli message` never modifies flags. Marking read is a separate, explicit
`dmail cli flag <uid> --seen`. `UnseenCount` uses `STATUS` rather than a full
listing, so the probe itself is cheap and side-effect free.

## Reading messages without side effects

`FetchMessage` uses `BODY.PEEK[]`, so opening a message does not set `\Seen`.
Marking read is an explicit `STORE` (`Client.MarkSeen`), which phase 3 wires to
a UI action rather than to mere viewing.

## Listing semantics

`--limit N` means "the N newest messages by `Date`", not "the last N sequence
numbers". The two disagree when mail is imported or a sender's clock is wrong,
so `List` fetches a window (4x the limit, at least 50 messages), sorts by date
descending with UID as tie-break, then truncates.
