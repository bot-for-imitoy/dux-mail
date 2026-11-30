# dux-mail IPC protocol (v1)

The daemon (`dmail daemon`) and its clients speak a small line-delimited JSON
protocol over a Unix stream socket.

```text
$XDG_RUNTIME_DIR/dux-mail/sock          # default
$TMPDIR/dux-mail-<uid>/sock             # when XDG_RUNTIME_DIR is unset
```

The socket is created with mode `0600` inside a `0700` directory, so only the
owning user can connect. There is no authentication beyond that: **never expose
this socket over a network transport.**

Methods: `ping`, `status`, `list`, `message`, `mailboxes`, `send`,
`folders.list`, `folders.create`, `folders.rename`, `folders.delete`,
`draft.save`, `attachment.download`, `shutdown`.

Events (opt-in per request via `subscribe`): `attachment.progress`,
`attachment.done`, `draft.saved`.

## Framing

One JSON object per line, terminated by `\n`, in both directions. A connection
carries any number of request/response pairs, sequentially. There is no
pipelining requirement — clients that want concurrency open more connections,
which the daemon supports (64 by default).

Lines longer than 1 MiB are refused.

## Version field

Every request and every response carries `"v"`. The current version is **1**.

* Client sends `"v": 1`.
* Server echoes its own supported version in `"v"`.
* A request with a missing, lower, or higher `v` is rejected with
  `version_mismatch` and the connection **stays open**.
* A client that receives a response with a different `v` than it sent must
  treat the daemon as incompatible and report it, not retry blindly.

Adding fields is backward compatible; removing or re-typing a field requires a
version bump.

## Request

```json
{"v": 1, "id": "r42-1", "method": "list", "params": {"limit": 3}}
```

| Field | Type | Required | Meaning |
|---|---|---|---|
| `v` | int | yes | Protocol version. |
| `id` | string | no | Correlates the response. Echoed verbatim, including on errors. |
| `method` | string | yes | One of the methods below. |
| `params` | object | no | Method-specific. |

## Response

Success:

```json
{"v": 1, "id": "r42-1", "ok": true, "data": { ... }}
```

Failure:

```json
{"v": 1, "id": "r42-1", "ok": false, "error": {"code": "unknown_method", "message": "...", "hint": "..."}}
```

`data` is present exactly when `ok` is true; `error` exactly when it is false.
`ok: true` with no `data` is valid (no payload).

## Error codes

Errors are **structured and stable**: clients branch on `code`, and show
`message` plus `hint` to the user. A protocol-level error never closes the
connection; only a transport failure does.

| Code | Meaning | Typical cause |
|---|---|---|
| `bad_request` | Malformed JSON or invalid/missing params. | Missing `method`, `uid` = 0. |
| `unknown_method` | `method` is not supported. | Typo, or a client newer than the daemon. |
| `version_mismatch` | Unsupported `v`. | Mixed daemon/client versions. |
| `no_account` | No account could be resolved. | Empty config, unknown `account` key. |
| `auth_failed` | The provider refused the credentials. | IMAP disabled, wrong client password. |
| `upstream_error` | The mail server or local cache failed. | Network error, refused connection. |
| `not_found` | The mailbox or UID does not exist. | Stale UID after a delete. |
| `not_confirmed` | `confirmed` was not true for a real send or a draft save. | Client skipped acknowledgement. |
| `send_forbidden` | Recipient outside the send allowlist. | Default allows only the owner. |
| `conflict` | The operation is refused by policy. | Renaming/deleting `INBOX`; deleting a non-empty mailbox without `confirmed`; a second folder mutation while one is running. |
| `too_large` | A payload exceeds the configured limit. | An oversized attachment download (phase 5). |
| `not_implemented` | Reserved method, not wired up yet. | A client built against a newer contract. |
| `internal_error` | Unexpected daemon failure. | A bug; the daemon stays up. |

`auth_failed` carries a `hint` pointing at the provider's client-access
settings. Credentials are never included in `message`; account addresses are
redacted as `b***@example.com` or `*@example.com`.

## Methods

### `ping`

Liveness probe. Requires no account, so it works even when the configuration is
broken.

Request:

```json
{"v": 1, "id": "1", "method": "ping"}
```

Response:

```json
{"v": 1, "id": "1", "ok": true, "data": {"pong": true, "version": 1, "time": "2026-11-30T18:30:00+08:00"}}
```

### `status`

Daemon state, account inventory, and — importantly — the active credential
backend. Clients must surface `credential_warning` whenever
`credential_secure` is false.

Request:

```json
{"v": 1, "id": "2", "method": "status"}
```

Response:

```json
{
  "v": 1, "id": "2", "ok": true,
  "data": {
    "version": 1,
    "pid": 4812,
    "uptime_sec": 137,
    "socket": "/run/user/1000/dux-mail/sock",
    "credential_backend": "file",
    "credential_secure": false,
    "credential_warning": "credentials are stored in a local file, NOT in the keyring: /home/u/.config/dux-mail/credentials (unencrypted, permissions 0600, readable by this user and by root)",
    "credential_reason": "no D-Bus session bus (DBUS_SESSION_BUS_ADDRESS is unset)",
    "credential_path": "/home/u/.config/dux-mail/credentials",
    "config_path": "/home/u/.config/dux-mail/config.toml",
    "connected": true,
    "accounts": [
      {"email": "b***@example.com", "default": true, "has_password": true, "imap_host": "imap.example.com"}
    ]
  }
}
```

### `list`

Recent messages, newest first. `limit` means "the N newest by `Date`", not "the
last N sequence numbers"; the daemon over-fetches and sorts.

Request:

```json
{"v": 1, "id": "3", "method": "list",
 "params": {"account": "", "mailbox": "INBOX", "limit": 3, "unseen": false}}
```

| Param | Type | Default | Meaning |
|---|---|---|---|
| `account` | string | default account | E-mail address or account name. |
| `mailbox` | string | `INBOX` | Mailbox to list. |
| `limit` | int | 20 | Maximum messages, capped at 500. |
| `unseen` | bool | false | Only messages without `\Seen`. |

Response:

```json
{
  "v": 1, "id": "3", "ok": true,
  "data": {
    "mailbox": "INBOX",
    "total": 4,
    "source": "daemon",
    "fetched_at": "2026-11-30T18:30:02+08:00",
    "messages": [
      {
        "uid": 3,
        "seq": 3,
        "subject": "HTML only message",
        "from_name": "王五",
        "from_addr": "wangwu@example.test",
        "to": ["bot@example.test"],
        "date": "2025-11-30T11:05:00+08:00",
        "size": 296,
        "flags": null,
        "seen": false,
        "has_attachments": false
      }
    ]
  }
}
```

`total` is the mailbox size and ignores `limit`. `source` is `"daemon"` for
daemon-served data.

### `message`

Fetch and parse one message. Uses `BODY.PEEK[]`, so reading does **not** set
`\Seen`.

Request:

```json
{"v": 1, "id": "4", "method": "message",
 "params": {"account": "", "mailbox": "INBOX", "uid": 2}}
```

`uid` is required and must be non-zero; otherwise `bad_request`.

Response:

```json
{
  "v": 1, "id": "4", "ok": true,
  "data": {
    "uid": 2,
    "subject": "带附件的邮件",
    "from_name": "李四",
    "from_addr": "lisi@example.test",
    "date": "2025-11-30T10:45:00+08:00",
    "message_id": "<sample-2@example.test>",
    "text": "附件说明：请查收报表。",
    "html": "",
    "source": "daemon",
    "attachments": [
      {"part": 2, "filename": "report.pdf", "content_type": "application/pdf", "size": 19, "inline": false}
    ]
  }
}
```

`text` is always populated: an HTML-only message is converted to plain text.
`html` carries the original HTML when present.

### `mailboxes`

Request:

```json
{"v": 1, "id": "5", "method": "mailboxes", "params": {"account": ""}}
```

Response:

```json
{"v": 1, "id": "5", "ok": true, "data": {"mailboxes": ["Drafts", "INBOX", "Sent", "Trash"]}}
```

### `folders.list`

List mailboxes with RFC 6154 roles and per-folder counts. The answer is
authoritative when the server is reachable; otherwise the per-account cache in
`config.toml` is served with `cached: true` and a `warning`.

```json
{"v": 1, "id": "6", "method": "folders.list",
 "params": {"account": "", "refresh": false}}
```

```json
{"v": 1, "id": "6", "ok": true, "data": {
  "account": "bot@example.test",
  "folders": [
    {"name": "INBOX", "delimiter": "/", "messages": 4, "unseen": 3,
     "uid_validity": 1728000001},
    {"name": "Drafts", "delimiter": "/", "messages": 0, "unseen": 0,
     "uid_validity": 1728000002, "special_use": "drafts",
     "special_use_source": "name"}
  ],
  "special": {"drafts": "Drafts", "sent": "Sent", "trash": "Trash"}
}}
```

`special_use_source` is `server` (RFC 6154 attribute), `config` (a hand-edited
override in `config.toml`) or `name` (localised-name fallback: Drafts / 草稿箱 /
草稿, …). Role selection prefers that order.
`refresh: true` means "insist on server truth": the cache fallback is disabled
and an unreachable server is an error.

### `folders.create` / `folders.rename` / `folders.delete`

```json
{"v": 1, "id": "7", "method": "folders.rename",
 "params": {"from": "Drafts", "to": "Outbox", "dry_run": false}}
```

```json
{"v": 1, "id": "7", "ok": true, "data": {
  "account": "bot@example.test", "name": "Outbox", "old_name": "Drafts",
  "uid_validity_before": 1728000002, "uid_validity_after": 1728000002,
  "cache_invalidated": false, "dry_run": false,
  "plan": ["STATUS \"Drafts\" (UIDVALIDITY)",
           "RENAME \"Drafts\" \"Outbox\"",
           "LIST \"\" \"*\"",
           "STATUS \"Outbox\" (UIDVALIDITY MESSAGES)"]
}}
```

`plan` is the exact IMAP command sequence, so `dry_run: true` is a faithful
preview. `folders.create` params: `name`, `dry_run`. `folders.delete` params:
`name`, `confirmed`, `dry_run`.

Rules the daemon enforces, never delegating them to the client:

- **`INBOX` is refused** for rename and delete (`conflict`). Not gated by
  `confirmed`: no confirmation makes it safe (RFC 7044).
- **Rename is not atomic.** After `RENAME` the daemon re-runs `LIST`, compares
  the destination's `UIDVALIDITY` with the source's, and reports the result in
  `uid_validity_before` / `after`. A change (or an unknown value) sets
  `cache_invalidated: true` and drops the cached UIDs for that mailbox.
- **Deleting mail needs consent.** A mailbox whose `MESSAGES` is non-zero is
  refused unless `confirmed: true`; the `hint` points at `--yes`. The dry run
  restates how many messages would be lost.
- **One mutation at a time per account.** A second request while one runs gets
  `conflict` instead of interleaving two command sequences on one connection.

### Events

A client opts in per request with `subscribe`; events are only written to
clients that asked for them. An event carries `event` instead of `id`/`ok`:

```json
{"v": 1, "event": "attachment.progress", "data": {"message_uid": 2, "part_id": 1, "received": 4096, "total": 19431, "percent": 21}}
```

| Event | Payload | Emitted by |
|---|---|---|
| `attachment.progress` | `attachment.progress` data | `attachment.download` |
| `attachment.done` | `attachment.done` data | `attachment.download` |
| `draft.saved` | `draft.saved` data | `draft.save` |

### `draft.save`

Store a draft with IMAP `APPEND`. This method never reaches SMTP: saving and
sending are separate paths, and only `send` consults the allowlist.

```json
{"v": 1, "id": "8", "method": "draft.save", "params": {
  "account": "",
  "mailbox": "",
  "uid": 0,
  "to": ["you@example.test"],
  "cc": [], "bcc": [],
  "subject": "草稿：明天再发",
  "body": "第一行\n第二行\n",
  "message_id": "",
  "confirmed": true,
  "dry_run": false
}}
```

```json
{"v": 1, "id": "8", "ok": true, "data": {
  "account": "bot@example.test", "mailbox": "Drafts",
  "uid": 12, "uid_validity": 1728000002,
  "message_id": "<0c82…@example.test>",
  "replaced": true,
  "plan": ["APPEND \"Drafts\" (\\Draft) \"…\" {369}", "UID STORE 11 +FLAGS (\\Deleted)", "UID EXPUNGE 11"],
  "warning": "", "reconcile": false, "dry_run": false
}}
```

Guarantees the daemon enforces:

- **Exactly `\Draft`, never `\Seen`.** A draft marked seen looks sent in most
  webmail views, which is the confusion this avoids.
- **Append first, remove the previous copy second.** The old UID (or every copy
  sharing `message_id`) is deleted only after the new copy is confirmed stored.
  If that removal fails, the new draft is still there and `warning` says the
  extra copy remains — recoverable and visible rather than lost.
- **`confirmed` is required.** `dry_run` needs no confirmation: it returns the
  IMAP `plan` and the rendered `preview` (RFC 5322, `text/plain; charset=utf-8`)
  and stores nothing.
- **Idempotent by UID or Message-ID.** `uid` targets one draft; otherwise the
  stable `message_id` is searched (`HEADER Message-ID`) and older copies are
  removed. Without UIDPLUS the UID is learned from that same search.
- **The local record is advisory.** If `config.toml` cannot be updated after a
  successful APPEND, the response sets `reconcile: true` and a `warning`; the
  next save finds the draft by Message-ID, so nothing is lost.

`draft.saved` is emitted to clients that subscribed; its payload mirrors
`uid`/`uid_validity`/`message_id`/`mailbox`.

### `attachment.download`

Stream one MIME part to disk. Read-only towards the mailbox (`BODY.PEEK`), but
it writes a file, so it takes `confirmed` like every other change.

```json
{"v": 1, "id": "9", "method": "attachment.download", "params": {
  "account": "", "mailbox": "INBOX",
  "message_uid": 2, "part_id": 2,
  "dest_dir": "/home/me/Downloads/dux-mail",
  "file_name": "", "path": "",
  "confirmed": true, "dry_run": false
}}
```

```json
{"v": 1, "id": "9", "ok": true, "data": {
  "path": "/home/me/Downloads/dux-mail/1d3c97c8f3a853ff/report.pdf",
  "name": "report.pdf", "size": 19,
  "sha256": "840a4b1dbee6…",
  "replaced": false, "dry_run": false,
  "plan": ["UID FETCH 2 BODY.PEEK[2] (application/pdf, base64)",
           "WRITE 0600 -> /home/me/Downloads/dux-mail/1d3c97c8f3a853ff/report.pdf",
           "RENAME temporary file into place only after a complete stream"]
}}
```

Path safety, enforced server-side and independently tested:

| Rule | Behaviour |
|---|---|
| Name sanitising | NFKC, then `/`, `\`, `:`, NUL and control characters become `_`; `..` collapses; dots/spaces trimmed; truncated to 200 bytes; unusable names become `attachment-<part>.<ext>`. |
| Destination | `<dest_dir>/<sha256(Message-ID)[:16]>/<name>`, `filepath.Clean`ed and checked to remain inside `dest_dir`; a symlinked per-message directory is refused. |
| Creation | `O_CREAT|O_EXCL|O_NOFOLLOW`, mode `0600`; directories `0700`; a taken name (including a symlink) becomes `-1`, `-2`, … — **never** overwritten. |
| Publication | Bytes go to a temporary file in the same directory and are `rename`d into place only when complete and synced. |
| Size | `maxAttachmentBytes` (50 MiB) is enforced while streaming; exceeding it aborts, returns `too_large`, and removes the temporary file. |

`--dry-run` (no `confirmed` needed) returns the `plan` and the exact target
`path` without creating anything. `attachment.progress` fires once per percent
step (bytes received/total), and `attachment.done` carries the final path, size
and SHA-256.

### `send`

Send a message through SMTP.

Two independent safety flags govern this method, and neither implies the other:

| Request | Behaviour |
|---|---|
| `dry_run: false`, `confirmed: false` | rejected with `not_confirmed` |
| `dry_run: true`, `confirmed: false` | preview returned, nothing sent |
| `dry_run: true`, `confirmed: true` | preview returned, nothing sent |
| `dry_run: false`, `confirmed: true` | **actually sent** |

Recipients must also be on the send allowlist (default: the account owner
only, via `DUXMAIL_SEND_ALLOWLIST`). An off-list recipient is rejected with
`send_forbidden` before any connection is opened.

Preview request:

```json
{"v": 1, "id": "s1", "method": "send",
 "params": {"to": ["bot@imitoy.top"], "subject": "[dmail test] hello",
            "body": "正文", "dry_run": true}}
```

Preview response — note `sent: false` and the full rendered message:

```json
{"v": 1, "id": "s1", "ok": true,
 "data": {"dry_run": true, "sent": false, "to": ["bot@imitoy.top"],
          "subject": "[dmail test] hello", "attachments": 0, "total_bytes": 12,
          "allowlist": "allowlist (built-in default): bot@imitoy.top",
          "message_preview": "Date: ...\r\nSubject: =?UTF-8?q?...?=\r\n..."}}
```

Real send request:

```json
{"v": 1, "id": "s2", "method": "send",
 "params": {"to": ["bot@imitoy.top"], "subject": "hello", "body": "hi",
            "dry_run": false, "confirmed": true}}
```

Delivered response:

```json
{"v": 1, "id": "s2", "ok": true,
 "data": {"dry_run": false, "sent": true, "to": ["bot@imitoy.top"],
          "subject": "hello", "attachments": 0, "total_bytes": 2,
          "allowlist": "allowlist (built-in default): bot@imitoy.top"}}
```

Unconfirmed send:

```json
{"v": 1, "id": "s3", "ok": false,
 "error": {"code": "not_confirmed",
           "message": "the message was not confirmed; set \"confirmed\": true to send it",
           "hint": "preview first with \"dry_run\": true"}}
```

Forbidden recipient:

```json
{"v": 1, "id": "s4", "ok": false,
 "error": {"code": "send_forbidden",
           "message": "recipient not allowed: stranger@example.com — this build only sends to bot@imitoy.top (override with DUXMAIL_SEND_ALLOWLIST)",
           "hint": "allowlist (built-in default): bot@imitoy.top"}}
```

Attachments are given as absolute paths on the daemon host:

```json
{"v": 1, "method": "send",
 "params": {"to": ["bot@imitoy.top"], "subject": "with file", "body": "see attached",
            "attachments": ["/tmp/report.pdf"], "confirmed": true, "dry_run": true}}
```

A dry run may be performed without confirmation — that is the point of a
preview — but it can never deliver. `confirmed` is only meaningful when
`dry_run` is false; the daemon requires it exactly then.

The CLI follows the same rule: `dmail cli send --dry-run` previews with exit 0
and no `--yes`, while a real send without `--yes` exits 5 and transmits
nothing.

### `shutdown`

Ask the daemon to exit gracefully. The response is sent before shutdown
completes, so the caller gets a clean acknowledgement. Idempotent.

Request:

```json
{"v": 1, "id": "6", "method": "shutdown"}
```

Response:

```json
{"v": 1, "id": "6", "ok": true, "data": {"bye": true}}
```

## Error examples

Unknown method — note the connection stays usable:

```json
{"v": 1, "id": "7", "ok": false,
 "error": {"code": "unknown_method", "message": "unknown method \"frobnicate\"",
           "hint": "supported methods: ping, status, list, message, mailboxes, send, shutdown"}}
```

Version mismatch:

```json
{"v": 1, "id": "8", "ok": false,
 "error": {"code": "version_mismatch", "message": "client speaks v99 but this daemon supports v1",
           "hint": "upgrade dmail, or restart the daemon after upgrading"}}
```

Authentication failure, with a provider hint and no secret material:

```json
{"v": 1, "id": "9", "ok": false,
 "error": {"code": "auth_failed", "message": "imap login as b***@example.com: imap: NO LOGIN failed.",
           "hint": "enable IMAP/SMTP in the provider's webmail settings, or create a client-specific password"}}
```

## Client behaviour

`internal/ipc.Client` implements the rules above:

* one connection per call, so concurrent calls cannot interleave
* request IDs are generated and verified; a mismatched ID is an error
* `ErrDaemonUnavailable` distinguishes "no daemon" from "daemon said no"
* `RawCall` exists for protocol tests that need to send malformed traffic

CLI resolution order: `--demo` → `--direct` → running daemon → direct
connection → fake server. See `docs/ARCH.md`.
