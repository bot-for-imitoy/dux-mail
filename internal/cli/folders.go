package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// Folder mutations are daemon-only on purpose: the daemon owns the per-account
// folder cache, the UIDVALIDITY comparison that makes a rename safe, and the
// serialisation that stops two renames interleaving on one IMAP connection.
// A direct connection would silently lose all three, so it is refused instead.

// errFoldersNeedDaemon explains why a folder change needs the daemon.
var errFoldersNeedDaemon = errors.New("folder changes need the dmail daemon: start it with `dmail daemon --background`")

// folderRow is one line of `dmail cli folders`.
type folderRow struct {
	Name             string `json:"name"`
	SpecialUse       string `json:"special_use,omitempty"`
	SpecialUseSource string `json:"special_use_source,omitempty"`
	UIDValidity      uint32 `json:"uid_validity"`
	Messages         uint32 `json:"messages"`
	Unseen           uint32 `json:"unseen"`
}

// folderListing is the whole answer, in a shape that is stable for scripts.
type folderListing struct {
	Source  string            `json:"source"`
	Account string            `json:"account"`
	Cached  bool              `json:"cached,omitempty"`
	Warning string            `json:"warning,omitempty"`
	Special map[string]string `json:"special,omitempty"`
	Folders []folderRow       `json:"folders"`
}

// Folders lists mailboxes with roles and counts, via the daemon when one is
// running and directly otherwise.
func (s *Session) Folders(refresh bool) (*folderListing, error) {
	if s.IPC != nil {
		var data ipc.FoldersListData
		if _, err := s.IPC.Call(ipc.MethodFoldersList, ipc.FoldersListParams{Refresh: refresh}, &data); err != nil {
			return nil, err
		}
		out := &folderListing{
			Source:  string(s.Source),
			Account: data.Account,
			Cached:  data.Cached,
			Warning: data.Warning,
			Special: map[string]string{},
		}
		for role, name := range map[string]string{
			"drafts": data.Special.Drafts, "sent": data.Special.Sent,
			"trash": data.Special.Trash, "junk": data.Special.Junk,
			"archive": data.Special.Archive,
		} {
			if name != "" {
				out.Special[role] = name
			}
		}
		for _, f := range data.Folders {
			out.Folders = append(out.Folders, folderRow{
				Name:             f.Name,
				SpecialUse:       f.SpecialUse,
				SpecialUseSource: f.Source,
				UIDValidity:      f.UIDValidity,
				Messages:         f.Messages,
				Unseen:           f.Unseen,
			})
		}
		return out, nil
	}

	folders, err := s.Client.Folders()
	if err != nil {
		return nil, err
	}
	out := &folderListing{Source: string(s.Source), Special: map[string]string{}}
	if s.Account != nil {
		out.Account = s.Account.Email
	}
	for role, name := range mail.RoleNames(folders) {
		out.Special[role] = name
	}
	for _, f := range folders {
		out.Folders = append(out.Folders, folderRow{
			Name:             f.Name,
			SpecialUse:       f.SpecialUse,
			SpecialUseSource: f.SpecialUseSource,
			UIDValidity:      f.UIDValidity,
			Messages:         f.Messages,
			Unseen:           f.Unseen,
		})
	}
	return out, nil
}

// CreateFolder creates a mailbox through the daemon.
func (s *Session) CreateFolder(name string, dryRun bool) (*ipc.FolderMutationData, error) {
	if s.IPC == nil {
		return nil, errFoldersNeedDaemon
	}
	var out ipc.FolderMutationData
	_, err := s.IPC.Call(ipc.MethodFoldersCreate, ipc.FoldersCreateParams{Name: name, DryRun: dryRun}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RenameFolder renames a mailbox through the daemon.
func (s *Session) RenameFolder(from, to string, dryRun bool) (*ipc.FolderMutationData, error) {
	if s.IPC == nil {
		return nil, errFoldersNeedDaemon
	}
	var out ipc.FolderMutationData
	_, err := s.IPC.Call(ipc.MethodFoldersRename, ipc.FoldersRenameParams{From: from, To: to, DryRun: dryRun}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteFolder deletes a mailbox through the daemon. confirmed is what allows
// a mailbox that still holds mail to be destroyed.
func (s *Session) DeleteFolder(name string, confirmed, dryRun bool) (*ipc.FolderMutationData, error) {
	if s.IPC == nil {
		return nil, errFoldersNeedDaemon
	}
	var out ipc.FolderMutationData
	_, err := s.IPC.Call(ipc.MethodFoldersDelete, ipc.FoldersDeleteParams{
		Name: name, Confirmed: confirmed, DryRun: dryRun,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RunFolders implements `dmail cli folders`.
func RunFolders(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("folders", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	refresh := fs.Bool("refresh", false, "ask the server even when a cached list exists")
	var src SourceFlags
	src.Bind(fs)
	if _, err := parseArgs(fs, args); err != nil {
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	list, err := sess.Folders(*refresh)
	if err != nil {
		Fail("folders", err)
		return 1
	}
	if *asJSON {
		if err := PrintJSON(stdout, list); err != nil {
			Fail("folders", err)
			return 1
		}
		return 0
	}

	for _, n := range sess.Notices {
		fmt.Fprintf(stdout, "# %s\n", n)
	}
	if list.Cached {
		fmt.Fprintf(stdout, "# %s\n", list.Warning)
	}

	// Stable order: INBOX first, then case-insensitive by name.
	sort.SliceStable(list.Folders, func(i, j int) bool {
		a, b := list.Folders[i].Name, list.Folders[j].Name
		if a == "INBOX" {
			return b != "INBOX"
		}
		if b == "INBOX" {
			return false
		}
		return strings.ToUpper(a) < strings.ToUpper(b)
	})

	nameW, roleW := DisplayWidth("NAME"), DisplayWidth("ROLE")
	for _, f := range list.Folders {
		if w := DisplayWidth(f.Name); w > nameW {
			nameW = w
		}
		if w := DisplayWidth(f.SpecialUse); w > roleW {
			roleW = w
		}
	}
	fmt.Fprintf(stdout, "%s  %s  %11s  %8s  %6s\n",
		PadRight("NAME", nameW), PadRight("ROLE", roleW), "UIDVALIDITY", "MESSAGES", "UNSEEN")
	for _, f := range list.Folders {
		fmt.Fprintf(stdout, "%s  %s  %11d  %8d  %6d\n",
			PadRight(f.Name, nameW), PadRight(f.SpecialUse, roleW),
			f.UIDValidity, f.Messages, f.Unseen)
	}
	for _, role := range []string{"drafts", "sent", "trash", "junk", "archive"} {
		if name := list.Special[role]; name != "" {
			fmt.Fprintf(stdout, "%s -> %s\n", role, name)
		}
	}
	return 0
}

// folderMutationArgs is shared by create/rename/delete.
type folderMutationArgs struct {
	dryRun bool
	yes    bool
}

func bindFolderMutation(fs *flag.FlagSet) *folderMutationArgs {
	args := &folderMutationArgs{}
	fs.BoolVar(&args.dryRun, "dry-run", false, "print the IMAP commands without changing anything")
	fs.BoolVar(&args.yes, "yes", false, "confirm a destructive change (required to delete a folder that holds mail)")
	return args
}

// printPlan shows the exact IMAP commands, before they run or instead of them.
func printPlan(w io.Writer, data *ipc.FolderMutationData, dryRun bool) {
	if data == nil || len(data.Plan) == 0 {
		return
	}
	if dryRun {
		fmt.Fprintln(w, "# plan (dry run, nothing sent):")
	} else {
		fmt.Fprintln(w, "# plan (executed):")
	}
	for _, line := range data.Plan {
		fmt.Fprintf(w, "  %s\n", line)
	}
}

// printMutationResult renders one mutation in the human format.
func printMutationResult(w io.Writer, verb string, data *ipc.FolderMutationData) {
	name := data.Name
	if data.OldName != "" {
		name = data.OldName + " -> " + data.Name
	}
	switch {
	case data.DryRun:
		fmt.Fprintf(w, "# dry run: %s %s would happen now\n", verb, name)
	case verb == "delete":
		fmt.Fprintf(w, "deleted %s\n", name)
	default:
		fmt.Fprintf(w, "%s %s\n", verb, name)
	}
	if data.UIDValidityBefore != 0 || data.UIDValidityAfter != 0 {
		fmt.Fprintf(w, "uidvalidity: %d -> %d\n", data.UIDValidityBefore, data.UIDValidityAfter)
	}
	if data.CacheInvalidated {
		fmt.Fprintln(w, "cache: message UIDs for this folder were discarded (UIDVALIDITY changed)")
	}
}

// RunFolderCreate implements `dmail cli folder-create NAME`.
func RunFolderCreate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("folder-create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	mut := bindFolderMutation(fs)
	var src SourceFlags
	src.Bind(fs)
	rest, err := parseArgs(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: dmail cli folder-create NAME [--dry-run] [--json]")
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	data, err := sess.CreateFolder(rest[0], mut.dryRun)
	if err != nil {
		Fail("folder-create", err)
		return 1
	}
	if *asJSON {
		if err := PrintJSON(stdout, data); err != nil {
			Fail("folder-create", err)
			return 1
		}
		return 0
	}
	printPlan(stdout, data, mut.dryRun)
	printMutationResult(stdout, "created", data)
	return 0
}

// RunFolderRename implements `dmail cli folder-rename FROM TO`.
func RunFolderRename(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("folder-rename", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	mut := bindFolderMutation(fs)
	var src SourceFlags
	src.Bind(fs)
	rest, err := parseArgs(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) != 2 {
		fmt.Fprintln(stderr, "usage: dmail cli folder-rename FROM TO [--dry-run] [--json]")
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	data, err := sess.RenameFolder(rest[0], rest[1], mut.dryRun)
	if err != nil {
		Fail("folder-rename", err)
		return 1
	}
	if *asJSON {
		if err := PrintJSON(stdout, data); err != nil {
			Fail("folder-rename", err)
			return 1
		}
		return 0
	}
	printPlan(stdout, data, mut.dryRun)
	printMutationResult(stdout, "renamed", data)
	return 0
}

// RunFolderDelete implements `dmail cli folder-delete NAME`.
//
// The plan is always printed first, even when executing, so the operator can
// see exactly what ran. A folder that still holds mail additionally needs
// --yes; the dry run tells you how much mail is at stake.
func RunFolderDelete(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("folder-delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	mut := bindFolderMutation(fs)
	var src SourceFlags
	src.Bind(fs)
	rest, err := parseArgs(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: dmail cli folder-delete NAME [--dry-run] [--yes] [--json]")
		return 2
	}

	sess, code := src.Open(stderr)
	if sess == nil {
		return code
	}
	defer sess.Close()

	data, err := sess.DeleteFolder(rest[0], mut.yes, mut.dryRun)
	if err != nil {
		Fail("folder-delete", err)
		return 1
	}
	if *asJSON {
		if err := PrintJSON(stdout, data); err != nil {
			Fail("folder-delete", err)
			return 1
		}
		return 0
	}
	printPlan(stdout, data, mut.dryRun)
	printMutationResult(stdout, "delete", data)
	return 0
}
