package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"duxmail/internal/config"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// defaultSocketPath resolves $XDG_RUNTIME_DIR/dux-mail/sock.
func defaultSocketPath() (string, error) { return ipc.SocketPathFor() }

// Handle implements ipc.Handler: it validates and dispatches one request.
//
// Every error path returns a structured *ipc.Error; nothing here closes the
// connection, so a bad request never costs the client its session.
func (d *Daemon) Handle(req *ipc.Request) (any, *ipc.Error) {
	switch req.Method {
	case ipc.MethodPing:
		return ipc.PingData{Pong: true, Version: ipc.Version, Time: time.Now().Format(time.RFC3339)}, nil
	case ipc.MethodStatus:
		return d.statusData(), nil
	case ipc.MethodList:
		return d.handleList(req)
	case ipc.MethodMessage:
		return d.handleMessage(req)
	case ipc.MethodMailboxes:
		return d.handleMailboxes(req)
	case ipc.MethodFoldersList:
		return d.handleFoldersList(req)
	case ipc.MethodFoldersCreate:
		return d.handleFolderCreate(req)
	case ipc.MethodFoldersRename:
		return d.handleFolderRename(req)
	case ipc.MethodFoldersDelete:
		return d.handleFolderDelete(req)
	case ipc.MethodDraftSave:
		// Reached when a client calls through Handle directly (no subscription
		// support); the save still works, it just cannot emit draft.saved.
		return d.handleDraftSave(req, func(string, any) {})
	case ipc.MethodAttachmentDownload:
		return d.handleAttachmentDownload(req, func(string, any) {})
	case ipc.MethodSend:
		return d.handleSend(req)
	case ipc.MethodShutdown:
		// Acknowledge before stopping so the caller sees a clean response.
		d.RequestShutdown()
		return map[string]any{"bye": true}, nil
	default:
		return nil, &ipc.Error{
			Code:    ipc.CodeUnknownMethod,
			Message: fmt.Sprintf("unknown method %q", req.Method),
			Hint:    "supported methods: " + joinMethods(),
		}
	}
}

// HandleStream implements ipc.StreamingHandler: methods that may emit progress
// events are handled here, everything else delegates to Handle. The daemon sets
// this wherever it sets Handler, so a client that subscribes sees events and a
// client that does not is unaffected.
func (d *Daemon) HandleStream(req *ipc.Request, emit ipc.EventEmitter) (any, *ipc.Error) {
	switch req.Method {
	case ipc.MethodDraftSave:
		return d.handleDraftSave(req, emit)
	case ipc.MethodAttachmentDownload:
		return d.handleAttachmentDownload(req, emit)
	default:
		return d.Handle(req)
	}
}

func joinMethods() string {
	out := ""
	for i, m := range ipc.MethodNames {
		if i > 0 {
			out += ", "
		}
		out += m
	}
	return out
}

// statusData assembles the status payload, including the loud credential
// backend notice.
func (d *Daemon) statusData() ipc.StatusData {
	be := d.resolver.Backend()
	data := ipc.StatusData{
		Version:           ipc.Version,
		PID:               os.Getpid(),
		UptimeSec:         int64(d.Uptime().Seconds()),
		Socket:            d.SocketPath(),
		CredentialBackend: string(be.Kind),
		CredentialSecure:  be.Secure(),
		CredentialWarning: be.Warning(),
		CredentialReason:  be.Reason,
		CredentialPath:    be.Path,
		ConfigPath:        d.resolver.Path(),
	}
	for _, a := range d.resolver.Accounts() {
		data.Accounts = append(data.Accounts, ipc.AccountStatus{
			Email:    a.Email,
			Default:  a.Default,
			HasPass:  a.HasPassword,
			IMAPHost: a.IMAPHost,
		})
	}
	d.mu.Lock()
	data.Connected = len(d.sessions) > 0
	d.mu.Unlock()
	return data
}

// SocketPath returns the socket the daemon thinks it is serving.
func (d *Daemon) SocketPath() string {
	if d.opts.SocketPath != "" {
		return d.opts.SocketPath
	}
	p, err := defaultSocketPath()
	if err != nil {
		return ""
	}
	return p
}

// decodeParams decodes method parameters, reporting a structured error.
func decodeParams(req *ipc.Request, out any) *ipc.Error {
	if len(req.Params) == 0 || string(req.Params) == "null" {
		return nil
	}
	if err := json.Unmarshal(req.Params, out); err != nil {
		return &ipc.Error{
			Code:    ipc.CodeBadRequest,
			Message: fmt.Sprintf("invalid params for %s", req.Method),
			Hint:    err.Error(),
		}
	}
	return nil
}

func (d *Daemon) handleList(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.ListParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 500 {
		p.Limit = 500
	}
	if p.Mailbox == "" {
		p.Mailbox = "INBOX"
	}

	var res *mail.ListResult
	acc, err := d.call(p.Account, func(c *mail.Client) error {
		r, err := c.List(mail.ListOptions{Mailbox: p.Mailbox, Limit: p.Limit, Unseen: p.Unseen})
		if err != nil {
			return err
		}
		res = r
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}
	res.Source = "daemon"
	return res, nil
}

func (d *Daemon) handleMessage(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.MessageParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	if p.UID == 0 {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "uid is required and must be non-zero"}
	}
	if p.Mailbox == "" {
		p.Mailbox = "INBOX"
	}

	var msg *mail.Message
	acc, err := d.call(p.Account, func(c *mail.Client) error {
		m, err := c.FetchMessage(p.Mailbox, p.UID)
		if err != nil {
			return err
		}
		msg = m
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}
	msg.Source = "daemon"
	return msg, nil
}

func (d *Daemon) handleMailboxes(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.MailboxesParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	var names []string
	acc, err := d.call(p.Account, func(c *mail.Client) error {
		n, err := c.Mailboxes()
		if err != nil {
			return err
		}
		names = n
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}
	sort.Strings(names)
	return map[string]any{"mailboxes": names}, nil
}

// wrapMailError converts a mail-layer error into a structured IPC error with
// a stable code, preserving the provider's redacted text.
func (d *Daemon) wrapMailError(err error, acc *config.Account, key string) *ipc.Error {
	msg := err.Error()
	code := ipc.CodeUpstream

	lower := toLower(msg)
	switch {
	case containsFold(lower, "login") || containsFold(lower, "authentication") ||
		containsFold(lower, "auth"):
		code = ipc.CodeAuthFailed
	case containsFold(lower, "no account"):
		code = ipc.CodeNoAccount
	case containsFold(lower, "not found"):
		code = ipc.CodeNotFound
	}

	e := &ipc.Error{Code: code, Message: msg}
	if code == ipc.CodeAuthFailed {
		e.Hint = "enable IMAP/SMTP in the provider's webmail settings, or create a client-specific password"
	}
	if acc != nil {
		d.mu.Lock()
		d.lastErr[acc.Email] = msg
		d.mu.Unlock()
	}
	return e
}

func toLower(s string) string {
	b := []byte(s)
	for i := range b {
		if 'A' <= b[i] && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// handleSend implements the IPC `send` method.
//
// The two safety flags are independent and both required for delivery: DryRun
// previews, Confirmed acknowledges. A request that sets neither, or only
// dry_run, can never deliver mail.
func (d *Daemon) handleSend(req *ipc.Request) (any, *ipc.Error) {
	var p ipc.SendParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	if len(p.To) == 0 {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "send requires at least one recipient"}
	}

	policy := config.SendAllowlistFromEnv()
	all := append(append([]string{}, p.To...), p.CC...)
	if aerr := policy.CheckRecipients(all); aerr != nil {
		return nil, &ipc.Error{
			Code:    ipc.CodeSendForbidden,
			Message: aerr.Error(),
			Hint:    policy.Describe(),
		}
	}

	// Confirmation gate: a real send needs confirmed=true, and dry_run does
	// not imply it.
	if !p.Confirmed && !p.DryRun {
		return nil, &ipc.Error{
			Code:    ipc.CodeNotConfirmed,
			Message: "the message was not confirmed; set \"confirmed\": true to send it",
			Hint:    "preview first with \"dry_run\": true",
		}
	}

	acc, err := d.resolver.Resolve(p.Account)
	if err != nil {
		return nil, &ipc.Error{Code: ipc.CodeNoAccount, Message: err.Error()}
	}

	out := &mail.Outgoing{
		From:     acc.Email,
		FromName: acc.Name,
		To:       p.To,
		CC:       p.CC,
		Subject:  p.Subject,
		Body:     p.Body,
	}
	for _, path := range p.Attachments {
		out.Attachments = append(out.Attachments, mail.OutgoingAttachment{Path: path})
	}

	sender := mail.NewSender(acc)
	summary, serr := sender.Summarise(out)
	if serr != nil {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: serr.Error()}
	}

	raw, sendErr := sender.Send(out, mail.SendOptions{DryRun: p.DryRun})
	if sendErr != nil {
		code := ipc.CodeUpstream
		msg := sendErr.Error()
		if containsFold(toLower(msg), "recipient not allowed") ||
			containsFold(toLower(msg), "allowlist") {
			code = ipc.CodeSendForbidden
		}
		return nil, &ipc.Error{Code: code, Message: msg}
	}

	data := &ipc.SendData{
		DryRun:      p.DryRun,
		Sent:        !p.DryRun,
		To:          out.To,
		CC:          out.CC,
		Subject:     out.Subject,
		Attachments: len(out.Attachments),
		TotalBytes:  summary.TotalBytes,
		Allowlist:   policy.Describe(),
	}
	if p.DryRun {
		data.MessagePreview = string(raw)
	}
	return data, nil
}
