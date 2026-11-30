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
)

// MethodNames lists every supported method, in documentation order.
var MethodNames = []string{
	MethodPing, MethodStatus, MethodList, MethodMessage, MethodMailboxes, MethodShutdown,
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
	// CodeInternal means an unexpected daemon failure.
	CodeInternal = "internal_error"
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
