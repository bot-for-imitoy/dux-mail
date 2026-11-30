// Package ipc defines the wire protocol between the dmail daemon and its
// clients, and implements both ends over a Unix socket.
//
// The protocol is line-delimited JSON: exactly one JSON object per line, in
// both directions. Every object carries a "v" field holding the protocol
// version, so a mismatch is detected immediately instead of being
// misinterpreted as a malformed request.
package ipc

import (
	"encoding/json"
	"fmt"
)

// Version is the current protocol version. It is sent in every request and
// every response.
const Version = 1

// Method names supported by the daemon.
const (
	// MethodPing is a liveness probe; it requires no account.
	MethodPing = "ping"
	// MethodStatus reports daemon state, accounts and the credential backend.
	MethodStatus = "status"
	// MethodList lists recent messages in a mailbox.
	MethodList = "list"
	// MethodMessage fetches and parses one message by UID.
	MethodMessage = "message"
	// MethodMailboxes lists mailbox names.
	MethodMailboxes = "mailboxes"
	// MethodShutdown asks the daemon to exit gracefully.
	MethodShutdown = "shutdown"
	// MethodSend sends a message through SMTP.
	MethodSend = "send"

	// --- phase 5 increment (additive; no existing field changed) ---------

	// MethodFoldersList lists mailboxes with RFC 6154 special-use flags.
	MethodFoldersList = "folders.list"
	// MethodFoldersCreate creates a mailbox.
	MethodFoldersCreate = "folders.create"
	// MethodFoldersRename renames a mailbox.
	MethodFoldersRename = "folders.rename"
	// MethodFoldersDelete deletes a mailbox.
	MethodFoldersDelete = "folders.delete"
	// MethodDraftSave stores a message in the drafts mailbox via APPEND.
	MethodDraftSave = "draft.save"
	// MethodAttachmentDownload streams one MIME part to disk.
	MethodAttachmentDownload = "attachment.download"
)

// Event names emitted by the daemon.
//
// Events are server-to-client lines that are not responses: they carry no "id"
// but an "event" field. A client opts in per request with "subscribe"; a client
// that does not subscribe never sees one, so the protocol stays
// request/response for existing callers.
const (
	// EventAttachmentProgress reports download progress.
	EventAttachmentProgress = "attachment.progress"
	// EventAttachmentDone reports a completed download.
	EventAttachmentDone = "attachment.done"
	// EventDraftSaved reports a stored draft.
	EventDraftSaved = "draft.saved"
)

// EventNames lists every event a client may subscribe to.
var EventNames = []string{
	EventAttachmentProgress, EventAttachmentDone, EventDraftSaved,
}

// MethodNames lists every supported method, in documentation order.
var MethodNames = []string{
	MethodPing, MethodStatus, MethodList, MethodMessage, MethodMailboxes,
	MethodSend, MethodShutdown,
	MethodFoldersList, MethodFoldersCreate, MethodFoldersRename, MethodFoldersDelete,
	MethodDraftSave, MethodAttachmentDownload,
}

// Error codes returned in Error.Code.
//
// These are stable identifiers: clients may branch on them. Only transport
// failures close the connection; every protocol-level problem is reported as
// a structured error and the connection stays open.
const (
	// CodeBadRequest means the line was not valid JSON or failed validation.
	CodeBadRequest = "bad_request"
	// CodeUnknownMethod means Method is not a supported method.
	CodeUnknownMethod = "unknown_method"
	// CodeVersionMismatch means the client's "v" is not supported.
	CodeVersionMismatch = "version_mismatch"
	// CodeNoAccount means no account could be resolved for the request.
	CodeNoAccount = "no_account"
	// CodeAuthFailed means the provider refused the credentials.
	CodeAuthFailed = "auth_failed"
	// CodeUpstream means the mail server (or the local cache) failed.
	CodeUpstream = "upstream_error"
	// CodeNotFound means the requested object (mailbox, UID) does not exist.
	CodeNotFound = "not_found"
	// CodeNotConfirmed means the caller did not set "confirmed": the daemon
	// will not send mail without an explicit acknowledgement.
	CodeNotConfirmed = "not_confirmed"
	// CodeSendForbidden means the recipient is outside the send allowlist.
	CodeSendForbidden = "send_forbidden"
	// CodeInternal means an unexpected daemon failure.
	CodeInternal = "internal_error"
	// CodeNotImplemented means the method is reserved but not yet wired up.
	CodeNotImplemented = "not_implemented"
	// CodeConflict means the operation is refused by policy: renaming or
	// deleting INBOX, deleting a non-empty mailbox without confirmation.
	CodeConflict = "conflict"
	// CodeTooLarge means an attachment exceeds the configured size limit.
	CodeTooLarge = "too_large"
)

// Request is one client request line.
type Request struct {
	// V is the protocol version; clients must send Version.
	V int `json:"v"`
	// ID correlates a response with its request. Optional but recommended;
	// when set it is echoed verbatim.
	ID string `json:"id,omitempty"`
	// Method is one of the Method* constants.
	Method string `json:"method"`
	// Params is method-specific. It is decoded again by the handler.
	Params json.RawMessage `json:"params,omitempty"`
	// Subscribe opts this connection into the named events for the duration of
	// the call. Unknown names are ignored rather than rejected, so a newer
	// client can subscribe to events an older daemon does not emit.
	Subscribe []string `json:"subscribe,omitempty"`
}

// Event is an unsolicited server-to-client line.
//
// It carries "event" instead of "id" and "ok", which is what lets a client
// tell it apart from a response without looking at the payload.
type Event struct {
	V     int             `json:"v"`
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Error is the structured failure carried by a Response.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Hint is optional operator-facing advice (for example, Alibaba IMAP
	// settings that must be enabled server-side).
	Hint string `json:"hint,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Hint != "" {
		return e.Code + ": " + e.Message + " (" + e.Hint + ")"
	}
	return e.Code + ": " + e.Message
}

// Response is one server response line.
type Response struct {
	V    int             `json:"v"`
	ID   string          `json:"id,omitempty"`
	OK   bool            `json:"ok"`
	Data json.RawMessage `json:"data,omitempty"`
	// Error is present exactly when OK is false.
	Error *Error `json:"error,omitempty"`
}

// --- method parameters and payloads ---------------------------------------

// ListParams selects messages.
type ListParams struct {
	Account string `json:"account,omitempty"`
	Mailbox string `json:"mailbox,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Unseen  bool   `json:"unseen,omitempty"`
}

// MessageParams selects one message.
type MessageParams struct {
	Account string `json:"account,omitempty"`
	Mailbox string `json:"mailbox,omitempty"`
	UID     uint32 `json:"uid"`
}

// MailboxesParams selects a mailbox listing.
type MailboxesParams struct {
	Account string `json:"account,omitempty"`
}

// SendParams is the payload of a send request.
//
// DryRun and Confirmed are separate on purpose: a client can preview without
// confirming, but it can never confirm implicitly by omitting a field.
type SendParams struct {
	Account     string   `json:"account,omitempty"`
	To          []string `json:"to"`
	CC          []string `json:"cc,omitempty"`
	Subject     string   `json:"subject,omitempty"`
	Body        string   `json:"body,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	// DryRun renders the message and returns it without sending.
	DryRun bool `json:"dry_run"`
	// Confirmed must be true for a real send. Absent or false yields
	// not_confirmed.
	Confirmed bool `json:"confirmed"`
}

// SendData is the payload of a successful send call.
type SendData struct {
	// DryRun mirrors the request so a client cannot mistake a preview for a
	// delivered message.
	DryRun         bool     `json:"dry_run"`
	Sent           bool     `json:"sent"`
	To             []string `json:"to"`
	CC             []string `json:"cc,omitempty"`
	Subject        string   `json:"subject,omitempty"`
	Attachments    int      `json:"attachments"`
	TotalBytes     int64    `json:"total_bytes"`
	Allowlist      string   `json:"allowlist"`
	MessagePreview string   `json:"message_preview,omitempty"`
}

// StatusData is the payload of a successful status call.
type StatusData struct {
	Version   int    `json:"version"`
	PID       int    `json:"pid"`
	UptimeSec int64  `json:"uptime_sec"`
	Socket    string `json:"socket"`
	// CredentialBackend is "keyring" or "file"; Secure is false for the file
	// backend, which is unencrypted.
	CredentialBackend string `json:"credential_backend"`
	CredentialSecure  bool   `json:"credential_secure"`
	// CredentialWarning is non-empty whenever the backend is not the keyring.
	CredentialWarning string `json:"credential_warning,omitempty"`
	// CredentialReason explains why the keyring was not used.
	CredentialReason string          `json:"credential_reason,omitempty"`
	CredentialPath   string          `json:"credential_path,omitempty"`
	ConfigPath       string          `json:"config_path,omitempty"`
	Accounts         []AccountStatus `json:"accounts,omitempty"`
	Connected        bool            `json:"connected"`
}

// AccountStatus is the per-account state reported by status.
type AccountStatus struct {
	Email    string `json:"email"`
	Default  bool   `json:"default"`
	HasPass  bool   `json:"has_password"`
	IMAPHost string `json:"imap_host"`
	Selected bool   `json:"selected,omitempty"`
	Error    string `json:"error,omitempty"`
}

// PingData is the payload of a successful ping.
type PingData struct {
	Pong    bool   `json:"pong"`
	Version int    `json:"version"`
	Time    string `json:"time"`
}

// ValidateVersion reports a structured error when v is unsupported.
func validateVersion(v int) *Error {
	if v == Version {
		return nil
	}
	if v == 0 {
		return &Error{
			Code:    CodeVersionMismatch,
			Message: fmt.Sprintf("missing protocol version; this daemon speaks v%d", Version),
			Hint:    "add \"v\": 1 to every request object",
		}
	}
	if v > Version {
		return &Error{
			Code:    CodeVersionMismatch,
			Message: fmt.Sprintf("client speaks v%d but this daemon supports v%d", v, Version),
			Hint:    "upgrade dmail, or restart the daemon after upgrading",
		}
	}
	return &Error{
		Code:    CodeVersionMismatch,
		Message: fmt.Sprintf("client speaks v%d but this daemon requires v%d", v, Version),
		Hint:    "upgrade the client",
	}
}

// --- phase 5 payloads -----------------------------------------------------

// FolderInfo describes one mailbox.
type FolderInfo struct {
	Name      string `json:"name"`
	Delimiter string `json:"delimiter,omitempty"`
	// Attributes are the raw LIST attributes, e.g. "\\HasNoChildren".
	Attributes []string `json:"attributes,omitempty"`
	// SpecialUse is the RFC 6154 role, if the server advertised one:
	// "drafts", "sent", "trash", "junk", "archive", "all" or "".
	SpecialUse  string `json:"special_use,omitempty"`
	UIDValidity uint32 `json:"uid_validity,omitempty"`
	Messages    uint32 `json:"messages"`
	Unseen      uint32 `json:"unseen"`
	// Source records how the special-use role was determined: "server" for
	// RFC 6154, "name" for a localised-name fallback, "" for none.
	Source string `json:"special_use_source,omitempty"`
}

// SpecialUseNames maps the roles dux-mail cares about to folder names.
type SpecialUseNames struct {
	Drafts  string `json:"drafts,omitempty"`
	Sent    string `json:"sent,omitempty"`
	Trash   string `json:"trash,omitempty"`
	Junk    string `json:"junk,omitempty"`
	Archive string `json:"archive,omitempty"`
}

// FoldersListData is the payload of folders.list.
type FoldersListData struct {
	Account string          `json:"account"`
	Folders []FolderInfo    `json:"folders"`
	Special SpecialUseNames `json:"special"`
	// Cached is true when the answer came from the local cache because the
	// server could not be reached.
	Cached bool `json:"cached,omitempty"`
	// Warning explains a degraded answer, e.g. "server unreachable; showing
	// the cached folder list".
	Warning string `json:"warning,omitempty"`
}

// FoldersListParams selects the account.
type FoldersListParams struct {
	Account string `json:"account,omitempty"`
	// Refresh forces a LIST even when a cached answer exists.
	Refresh bool `json:"refresh,omitempty"`
}

// FoldersCreateParams creates a mailbox.
type FoldersCreateParams struct {
	Account string `json:"account,omitempty"`
	Name    string `json:"name"`
	// DryRun prints the commands without creating anything.
	DryRun bool `json:"dry_run,omitempty"`
}

// FoldersRenameParams renames a mailbox.
//
// Renaming INBOX is refused outright, never confirmation-gated: no amount of
// consent makes the rename safe.
type FoldersRenameParams struct {
	Account string `json:"account,omitempty"`
	From    string `json:"from"`
	To      string `json:"to"`
	// DryRun prints the commands and the source UIDVALIDITY, changes nothing.
	DryRun bool `json:"dry_run,omitempty"`
}

// FoldersDeleteParams deletes a mailbox.
type FoldersDeleteParams struct {
	Account   string `json:"account,omitempty"`
	Name      string `json:"name"`
	Confirmed bool   `json:"confirmed"`
	DryRun    bool   `json:"dry_run,omitempty"`
}

// FolderMutationData is the payload of create/rename/delete.
type FolderMutationData struct {
	Account string `json:"account"`
	Name    string `json:"name"`
	// OldName is set by rename.
	OldName string `json:"old_name,omitempty"`
	// UIDValidityBefore and After expose the rename hazard: IMAP renames are
	// not atomic, and a changed UIDVALIDITY invalidates local UID caches.
	UIDValidityBefore uint32 `json:"uid_validity_before,omitempty"`
	UIDValidityAfter  uint32 `json:"uid_validity_after,omitempty"`
	// CacheInvalidated reports whether the local message cache was dropped.
	CacheInvalidated bool `json:"cache_invalidated"`
	// Plan lists the IMAP commands the operation would (or did) send, in
	// order, so a dry run is a faithful preview instead of a summary.
	Plan []string `json:"plan,omitempty"`
	// DryRun echoes the request; nothing was changed.
	DryRun bool `json:"dry_run"`
}

// DraftSaveParams stores a draft. Saving never sends: it uses APPEND, not SMTP.
type DraftSaveParams struct {
	Account string `json:"account,omitempty"`
	Mailbox string `json:"mailbox,omitempty"`
	// UID replaces an existing draft when non-zero.
	UID       uint32   `json:"uid,omitempty"`
	To        []string `json:"to,omitempty"`
	CC        []string `json:"cc,omitempty"`
	BCC       []string `json:"bcc,omitempty"`
	Subject   string   `json:"subject,omitempty"`
	Body      string   `json:"body,omitempty"`
	InReplyTo string   `json:"in_reply_to,omitempty"`
	// MessageID pins the identity of the draft for idempotent replacement on
	// servers without UIDPLUS.
	MessageID string `json:"message_id,omitempty"`
	// Confirmed acknowledges that this draft will appear on the server. Drafts
	// never reach SMTP, but an unconfirmed save could still surprise a user, so
	// the daemon requires the same explicit acknowledgement as sending.
	Confirmed bool `json:"confirmed,omitempty"`
	DryRun    bool `json:"dry_run,omitempty"`
}

// DraftSaveData is the payload of draft.save.
type DraftSaveData struct {
	Account     string `json:"account"`
	Mailbox     string `json:"mailbox"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uid_validity"`
	MessageID   string `json:"message_id"`
	// Replaced is true when an older draft was removed after the new one was
	// stored safely.
	Replaced bool `json:"replaced"`
	// Plan lists the IMAP commands, in the order they run. APPEND always comes
	// before the STORE/EXPUNGE of the previous copy.
	Plan []string `json:"plan,omitempty"`
	// Preview is the rendered RFC 5322 message, filled only for a dry run.
	Preview string `json:"preview,omitempty"`
	// Warning explains a degraded outcome that still stored the draft: the old
	// copy could not be removed, or the local record could not be written.
	Warning string `json:"warning,omitempty"`
	// Reconcile is true when the server has the draft but the local pointer is
	// stale, so the next save must (and will) find it by Message-ID.
	Reconcile bool `json:"reconcile,omitempty"`
	DryRun    bool `json:"dry_run,omitempty"`
}

// AttachmentDownloadParams fetches one MIME part to disk.
type AttachmentDownloadParams struct {
	Account    string `json:"account,omitempty"`
	Mailbox    string `json:"mailbox,omitempty"`
	MessageUID uint32 `json:"message_uid"`
	// PartID identifies the part: 1-based MIME part number, as reported by
	// Message.Attach[i].Part.
	PartID uint32 `json:"part_id"`
	// Path is the requested output path. When empty, FileName is used inside
	// DestDir. The daemon still sanitises and confines it.
	Path     string `json:"path,omitempty"`
	FileName string `json:"file_name,omitempty"`
	DestDir  string `json:"dest_dir,omitempty"`
	// Confirmed acknowledges writing a file to disk. Downloads never overwrite
	// (a collision becomes "-1"), but a stray 50 MB file is still a change the
	// caller must ask for.
	Confirmed bool `json:"confirmed,omitempty"`
	DryRun    bool `json:"dry_run,omitempty"`
}

// AttachmentDownloadData is the payload of attachment.download.
type AttachmentDownloadData struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
	Replaced bool   `json:"replaced"`
	// Plan lists the steps (FETCH section, destination write) in order.
	Plan []string `json:"plan,omitempty"`
	// DryRun echoes the request; no file was written.
	DryRun bool `json:"dry_run"`
}

// AttachmentProgressData is the payload of attachment.progress.
type AttachmentProgressData struct {
	MessageUID uint32 `json:"message_uid"`
	PartID     uint32 `json:"part_id"`
	Received   int64  `json:"received"`
	Total      int64  `json:"total"`
	Percent    int    `json:"percent"`
}

// AttachmentDoneData is the payload of attachment.done.
type AttachmentDoneData struct {
	MessageUID uint32 `json:"message_uid"`
	PartID     uint32 `json:"part_id"`
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256,omitempty"`
}

// DraftSavedData is the payload of draft.saved.
type DraftSavedData struct {
	Mailbox     string `json:"mailbox"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uid_validity"`
	MessageID   string `json:"message_id"`
}
