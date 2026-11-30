package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"duxmail/internal/ipc"
)

// errAttachmentsNeedDaemon explains why downloads are daemon-only: the daemon
// owns the IMAP session and the path-safety rules.
var errAttachmentsNeedDaemon = fmt.Errorf("downloading an attachment needs the dmail daemon: start it with `dmail daemon --background`")

// DownloadAttachment streams one attachment through the daemon, returning the
// progress/done events it emitted along the way.
func (s *Session) DownloadAttachment(p ipc.AttachmentDownloadParams) (*ipc.AttachmentDownloadData, []ipc.Event, error) {
	if s.IPC == nil {
		return nil, nil, errAttachmentsNeedDaemon
	}
	var out ipc.AttachmentDownloadData
	events, _, err := s.IPC.CallWithEvents(ipc.MethodAttachmentDownload, p,
		[]string{ipc.EventAttachmentProgress, ipc.EventAttachmentDone}, &out)
	if err != nil {
		return nil, events, err
	}
	return &out, events, nil
}

// RunAttachment implements `dmail attachment <subcommand>`.
func RunAttachment(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: dmail attachment download --uid N --part N [--dest DIR] [--dry-run] [--yes]")
		return 2
	}
	switch args[0] {
	case "download", "save":
		return RunAttachmentDownload(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, `dmail attachment — attachment download

Usage:
  dmail attachment download --uid N --part N [--mailbox NAME]
                            [--dest DIR] [--name FILE]
                            [--dry-run] [--yes] [--json]

The file lands in <dest>/<message-id-hash>/<sanitised name>. Names are sanitised
(no separators, no "..", 200-byte cap), the path is verified to stay inside
<dest>, files are created with O_EXCL|O_NOFOLLOW and 0600, written to a
temporary file, and renamed into place only when complete. An existing file or
symlink is never overwritten: a "-1" suffix is used instead.

  --dry-run   print the FETCH/write plan and the target path; writes nothing
  --yes       required to write the file
`)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown attachment command %q\n\n", args[0])
		return 2
	}
}

// RunAttachmentDownload implements `dmail attachment download`.
func RunAttachmentDownload(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("attachment download", flag.ContinueOnError)
	fs.SetOutput(stderr)
	uid := fs.Uint("uid", 0, "message UID")
	part := fs.Uint("part", 0, "MIME part number (see the message listing)")
	mailbox := fs.String("mailbox", "INBOX", "mailbox containing the message")
	dest := fs.String("dest", "", "destination directory (default: ~/Downloads/dux-mail)")
	name := fs.String("name", "", "override the attachment file name")
	dryRun := fs.Bool("dry-run", false, "print the plan and target path; write nothing")
	yes := fs.Bool("yes", false, "confirm writing the file")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	if _, err := parseArgs(fs, args); err != nil {
		return 2
	}
	if *uid == 0 || *part == 0 {
		fmt.Fprintln(stderr, "usage: dmail attachment download --uid N --part N [--dest DIR] [--dry-run] [--yes]")
		return 2
	}

	sess, err := OpenDaemon()
	if err != nil {
		Fail("attachment download", fmt.Errorf("%w (%v)", errAttachmentsNeedDaemon, err))
		return 1
	}
	defer sess.Close()

	data, events, err := sess.DownloadAttachment(ipc.AttachmentDownloadParams{
		Mailbox:    *mailbox,
		MessageUID: uint32(*uid),
		PartID:     uint32(*part),
		DestDir:    *dest,
		FileName:   *name,
		Confirmed:  *yes,
		DryRun:     *dryRun,
	})
	if err != nil {
		Fail("attachment download", err)
		return 1
	}

	if *asJSON {
		payload := map[string]any{"result": data}
		if len(events) > 0 {
			var decoded []map[string]any
			for _, ev := range events {
				var v any
				_ = json.Unmarshal(ev.Data, &v)
				decoded = append(decoded, map[string]any{"event": ev.Event, "data": v})
			}
			payload["events"] = decoded
		}
		if err := PrintJSON(stdout, payload); err != nil {
			Fail("attachment download", err)
			return 1
		}
		return 0
	}

	if *dryRun {
		fmt.Fprintln(stdout, "# plan (dry run, nothing written):")
	} else {
		fmt.Fprintln(stdout, "# plan (executed):")
	}
	for _, line := range data.Plan {
		fmt.Fprintf(stdout, "  %s\n", line)
	}
	for _, ev := range events {
		if ev.Event != ipc.EventAttachmentProgress {
			continue
		}
		var p ipc.AttachmentProgressData
		if err := json.Unmarshal(ev.Data, &p); err == nil {
			fmt.Fprintf(stdout, "# progress %3d%% (%d/%d bytes)\n", p.Percent, p.Received, p.Total)
		}
	}

	if *dryRun {
		fmt.Fprintf(stdout, "# dry run: would write %s\n", data.Path)
		return 0
	}
	fmt.Fprintf(stdout, "downloaded %s (%d bytes)\n", data.Name, data.Size)
	fmt.Fprintf(stdout, "path: %s\n", data.Path)
	if data.SHA256 != "" {
		fmt.Fprintf(stdout, "sha256: %s\n", data.SHA256)
	}
	if data.Replaced {
		fmt.Fprintf(stdout, "note: %q was taken, so a suffixed name was used\n", strings.TrimSpace(data.Name))
	}
	return 0
}
