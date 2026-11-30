package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"duxmail/internal/attach"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// attachmentLimit is the per-file byte cap; tests lower it to exercise the
// abort path without generating 50 MiB.
func (d *Daemon) attachmentLimit() int64 {
	if d.maxAttachment > 0 {
		return d.maxAttachment
	}
	return attach.DefaultMaxBytes
}

// handleAttachmentDownload implements `attachment.download`.
//
// Read-only with respect to the mailbox (BODY.PEEK), but it writes a file, so a
// dry run previews and `confirmed` gates the real download. The written path can
// never leave the destination: the name is sanitised, the directory is keyed by
// a hash of the Message-ID, and the writer claims names with O_EXCL|O_NOFOLLOW
// and publishes atomically, so an existing file or a symlink is never replaced.
func (d *Daemon) handleAttachmentDownload(req *ipc.Request, emit ipc.EventEmitter) (any, *ipc.Error) {
	var p ipc.AttachmentDownloadParams
	if e := decodeParams(req, &p); e != nil {
		return nil, e
	}
	if p.MessageUID == 0 {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "message_uid is required"}
	}
	if p.PartID == 0 {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "part_id is required"}
	}
	acc, e := d.resolveAccount(p.Account)
	if e != nil {
		return nil, e
	}

	mailbox := strings.TrimSpace(p.Mailbox)
	if mailbox == "" {
		mailbox = "INBOX"
	}
	destDir, requestedName, e := downloadTarget(p)
	if e != nil {
		return nil, e
	}

	var meta mail.AttachmentMeta
	_, err := d.call(acc.Email, func(c *mail.Client) error {
		m, err := c.AttachmentInfo(mailbox, p.MessageUID, int(p.PartID))
		if err != nil {
			return err
		}
		meta = m
		return nil
	})
	if err != nil {
		return nil, d.wrapMailError(err, acc, p.Account)
	}
	if requestedName == "" {
		requestedName = meta.Name
	}
	safeName := attach.SanitizeName(requestedName, int(p.PartID))
	preview, perr := attach.Target(destDir, meta.MessageID, safeName)
	if perr != nil {
		return nil, &ipc.Error{
			Code:    ipc.CodeConflict,
			Message: perr.Error(),
			Hint:    "choose a different destination directory",
		}
	}

	data := ipc.AttachmentDownloadData{
		Path:   preview,
		Name:   safeName,
		DryRun: p.DryRun,
		Plan: []string{
			fmt.Sprintf("UID FETCH %d BODY.PEEK[%d] (%s, %s)", p.MessageUID, p.PartID, meta.ContentType, encodingOrBinary(meta.Encoding)),
			fmt.Sprintf("WRITE 0600 -> %s", preview),
			"RENAME temporary file into place only after a complete stream",
		},
	}
	if p.DryRun {
		return data, nil
	}
	if !p.Confirmed {
		return nil, &ipc.Error{
			Code:    ipc.CodeNotConfirmed,
			Message: "attachment.download writes a file to disk and needs explicit confirmation",
			Hint:    "re-run with --yes (CLI); the download never overwrites an existing file",
		}
	}

	writer, werr := attach.Create(destDir, meta.MessageID, safeName, d.attachmentLimit())
	if werr != nil {
		return nil, attachmentError(werr)
	}

	// Progress is throttled: a chunk per 1% or 64 KiB keeps the socket quiet
	// without hiding a stall. The final event always fires at 100%.
	var lastPercent int = -1
	_, err = d.call(acc.Email, func(c *mail.Client) error {
		return c.StreamAttachment(mailbox, p.MessageUID, int(p.PartID), meta, writer,
			func(received, total int64) {
				percent := 0
				if total > 0 {
					percent = int(received * 100 / total)
				}
				// One event per percent step: enough to drive a bar without
				// flooding the socket on a slow 50 MB transfer.
				if percent == lastPercent {
					return
				}
				lastPercent = percent
				emit(ipc.EventAttachmentProgress, ipc.AttachmentProgressData{
					MessageUID: p.MessageUID,
					PartID:     p.PartID,
					Received:   received,
					Total:      total,
					Percent:    percent,
				})
			})
	})
	if err != nil {
		writer.Abort()
		return nil, attachmentError(err)
	}

	res, cerr := writer.Commit()
	if cerr != nil {
		return nil, attachmentError(cerr)
	}

	data.Path = res.Path
	data.Name = res.Name
	data.Size = res.Size
	data.SHA256 = res.SHA256
	// The requested name was taken (or unsafe), so a suffixed name was used.
	data.Replaced = res.Name != safeName

	emit(ipc.EventAttachmentDone, ipc.AttachmentDoneData{
		MessageUID: p.MessageUID,
		PartID:     p.PartID,
		Path:       res.Path,
		Size:       res.Size,
		SHA256:     res.SHA256,
	})
	return data, nil
}

// downloadTarget resolves the destination directory and an optional name.
//
// An explicit Path is split into its directory and file name, so the explicit
// path is still confined to the directory the caller named; it never becomes a
// path the daemon writes to verbatim.
func downloadTarget(p ipc.AttachmentDownloadParams) (destDir, name string, e *ipc.Error) {
	destDir = strings.TrimSpace(p.DestDir)
	name = strings.TrimSpace(p.FileName)
	path := strings.TrimSpace(p.Path)
	if path != "" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", "", &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		destDir = filepath.Dir(abs)
		name = filepath.Base(abs)
	}
	if destDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", &ipc.Error{Code: ipc.CodeBadRequest, Message: "dest_dir is required (no home directory)"}
		}
		destDir = filepath.Join(home, "Downloads", "dux-mail")
	}
	return destDir, name, nil
}

// attachmentError maps attach/mail errors onto stable IPC codes.
func attachmentError(err error) *ipc.Error {
	switch {
	case errors.Is(err, attach.ErrTooLarge):
		return &ipc.Error{
			Code:    ipc.CodeTooLarge,
			Message: err.Error(),
			Hint:    "raise the limit only if you trust the sender; the partial file has been removed",
		}
	case errors.Is(err, attach.ErrUnsafePath), errors.Is(err, attach.ErrNoName):
		return &ipc.Error{Code: ipc.CodeConflict, Message: err.Error()}
	default:
		return &ipc.Error{Code: ipc.CodeUpstream, Message: err.Error()}
	}
}

// encodingOrBinary names the transfer encoding in the dry-run plan.
func encodingOrBinary(enc string) string {
	if enc == "" {
		return "8bit/binary"
	}
	return enc
}
