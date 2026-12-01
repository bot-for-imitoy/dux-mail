// Package uicmd implements `dmail ui`: it prepares a JSON snapshot of the
// current mail state and hands the QML window to dux-qt-base (or to a plain
// `qml` renderer when dux-qt-base is not installed).
package uicmd

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"duxmail/internal/cli"
	"duxmail/internal/config"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// Options configures one UI launch.
type Options struct {
	// Demo uses the built-in fixture instead of a live account.
	Demo bool
	// Snapshot overrides where the JSON snapshot is written.
	Snapshot string
	// QMLPath overrides the QML entry point.
	QMLPath string
	// PrintOnly writes the snapshot and exits without launching a window.
	PrintOnly bool
	// Limit is how many messages the snapshot carries.
	Limit int
}

// SnapMessage is one message row in the snapshot.
type SnapMessage struct {
	UID            uint32 `json:"uid"`
	Subject        string `json:"subject"`
	FromName       string `json:"from_name"`
	FromAddr       string `json:"from_addr"`
	Date           string `json:"date"`
	Seen           bool   `json:"seen"`
	HasAttachments bool   `json:"has_attachments"`
	Size           int64  `json:"size"`
	Preview        string `json:"preview,omitempty"`
}

// Snapshot is the JSON document the QML layer reads.
//
// It is deliberately flat and pre-formatted: QML has no IMAP client, and the
// Go side remains the only code that talks to the server.
type Snapshot struct {
	Account       string     `json:"account"`
	Mailbox       string     `json:"mailbox"`
	Total         uint32     `json:"total"`
	Source        string     `json:"source"`
	DaemonRunning bool       `json:"daemon_running"`
	Credential    Credential `json:"credential"`
	// SendAllowlist is the permitted recipient list, shown by the composer.
	SendAllowlist  string        `json:"send_allowlist"`
	Messages       []SnapMessage `json:"messages"`
	Folders        []SnapFolder  `json:"folders,omitempty"`
	FoldersCached  bool          `json:"folders_cached,omitempty"`
	FoldersWarning string        `json:"folders_warning,omitempty"`
	// Theme carries the palette the UI should apply (matugen output, or a
	// hand-written file). Empty means "use DuxTheme's built-in defaults".
	Theme           map[string]string `json:"theme,omitempty"`
	Error           string            `json:"error,omitempty"`
	GeneratedAt     string            `json:"generated_at"`
	PreviewMaxChars int               `json:"preview_max_chars"`
}

// SnapFolder is one mailbox in the folder list, with the role resolved by the
// daemon (RFC 6154 or the localised-name fallback).
type SnapFolder struct {
	Name        string `json:"name"`
	SpecialUse  string `json:"special_use,omitempty"`
	Messages    uint32 `json:"messages"`
	Unseen      uint32 `json:"unseen"`
	UIDValidity uint32 `json:"uid_validity,omitempty"`
	Source      string `json:"special_use_source,omitempty"`
}

// Credential mirrors the status payload's credential view.
type Credential struct {
	Kind    string `json:"kind"`
	Secure  bool   `json:"secure"`
	Warning string `json:"warning,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Path    string `json:"path,omitempty"`
}

// previewChars is how much body text each row carries. The list only needs a
// line or two; the full body stays on the CLI.
const previewChars = 200

// Run implements `dmail ui`.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	printOnly := fs.Bool("print", false, "write the snapshot and exit (no window)")
	snapshot := fs.String("snapshot", "", "snapshot output path (default $XDG_RUNTIME_DIR/dux-mail/ui.json)")
	qmlPath := fs.String("qml", "", "QML entry point (default <repo>/qml/Main.qml)")
	themePath := fs.String("theme", "", "palette JSON (default $XDG_CONFIG_HOME/dux-mail/theme.json)")
	limit := fs.Int("limit", 50, "messages to put in the snapshot")
	renderer := fs.String("renderer", rendererAuto, "which QML runtime: auto, duxqt, qml6, host (see --help)")
	var src cli.SourceFlags
	src.Bind(fs) // provides --demo / --real / --direct
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: dmail ui [options]\n\nOptions:\n")
		fs.PrintDefaults()
		fmt.Fprintf(fs.Output(), "\n%s\n", rendererHelp)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := validateRenderer(*renderer); err != nil {
		fmt.Fprintf(stderr, "ui: %v\n\n%s\n", err, rendererHelp)
		return 2
	}
	demo := src.Demo

	path := *snapshot
	if path == "" {
		dir, err := snapshotDir()
		if err != nil {
			fmt.Fprintf(stderr, "ui: %v\n", err)
			return 1
		}
		path = filepath.Join(dir, "ui.json")
	}

	snap := BuildSnapshot(demo, *limit, src.Real)

	// The palette travels with the snapshot so both renderers (the plain qml
	// runtime and dux-qt-base) apply exactly the same colours, and so a theme
	// change never requires rebuilding or re-encoding anything.
	themeFile := *themePath
	if themeFile == "" {
		themeFile = DefaultThemePath()
	}
	if palette, perr := LoadPalette(themeFile); perr != nil {
		fmt.Fprintf(stderr, "ui: %v (using the built-in palette)\n", perr)
	} else if len(palette) > 0 {
		snap.Theme = palette
	}

	// A snapshot is a cache of mail headers, so it is 0600 like the rest.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		fmt.Fprintf(stderr, "ui: create snapshot dir: %v\n", err)
		return 1
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "ui: encode snapshot: %v\n", err)
		return 1
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		fmt.Fprintf(stderr, "ui: write snapshot: %v\n", err)
		return 1
	}

	if *printOnly {
		fmt.Fprintf(stdout, "snapshot: %s\n", path)
		fmt.Fprintf(stdout, "messages: %d of %d\n", len(snap.Messages), snap.Total)
		fmt.Fprintf(stdout, "source:   %s\n", snap.Source)
		if snap.Error != "" {
			fmt.Fprintf(stdout, "offline:  %s\n", snap.Error)
		}
		return 0
	}

	entry := *qmlPath
	if entry == "" {
		entry = defaultQMLPath()
	}
	if entry == "" {
		fmt.Fprintln(stderr, "ui: cannot locate qml/Main.qml; pass --qml")
		return 1
	}
	if _, statErr := os.Stat(entry); statErr != nil {
		fmt.Fprintf(stderr, "ui: %s: %v\n", entry, statErr)
		return 1
	}

	return Launch(entry, path, *renderer, stdout, stderr)
}

// BuildSnapshot gathers the mail state for the UI.
//
// It never fails: any problem becomes Snapshot.Error and the QML side renders
// the offline view. That is what keeps `dmail ui` safe to run anywhere.
func BuildSnapshot(demo bool, limit int, realOnly bool) *Snapshot {
	snap := &Snapshot{
		Mailbox:         "INBOX",
		GeneratedAt:     time.Now().Format(time.RFC3339),
		PreviewMaxChars: previewChars,
		SendAllowlist:   strings.Join(config.SendAllowlistFromEnv().Allowed, ", "),
	}
	if limit <= 0 {
		limit = 50
	}

	if demo {
		snap.Account = "bot@example.test"
		snap.Source = "demo"
		snap.Total = 4
		snap.Messages = demoMessages()
		snap.Folders = demoFolders()
		// Report the real backend even in demo mode: the credential warning is
		// about this machine, not about where the mail came from.
		fillLocalCredential(snap)
		return snap
	}

	// Prefer the daemon: it already holds warm connections.
	if sess, err := cli.OpenDaemon(); err == nil {
		defer sess.Close()
		snap.DaemonRunning = true
		if st, serr := sess.Status(); serr == nil {
			snap.Credential = Credential{
				Kind:    st.CredentialBackend,
				Secure:  st.CredentialSecure,
				Warning: st.CredentialWarning,
				Reason:  st.CredentialReason,
				Path:    st.CredentialPath,
			}
		}
		list, lerr := sess.List(mail.ListOptions{Limit: limit})
		if lerr == nil {
			snap.Account = firstAccount(sess)
			snap.Mailbox = list.Mailbox
			snap.Total = list.Total
			snap.Source = "daemon"
			snap.Messages = fromSummaries(list.Messages)
			fillFolders(snap, sess)
			return snap
		}
		snap.Error = lerr.Error()
	} else if !errors.Is(err, ipc.ErrDaemonUnavailable) {
		snap.Error = err.Error()
	}

	// Direct connection.
	direct, derr := cli.OpenDirect()
	if derr != nil {
		if snap.Error == "" {
			snap.Error = derr.Error()
		}
		fillLocalCredential(snap)
		return snap
	}
	defer direct.Close()

	list, lerr := direct.List(mail.ListOptions{Limit: limit})
	if lerr != nil {
		snap.Error = lerr.Error()
		fillLocalCredential(snap)
		return snap
	}
	snap.Account = direct.Account.Email
	snap.Mailbox = list.Mailbox
	snap.Total = list.Total
	snap.Source = "env"
	snap.Messages = fromSummaries(list.Messages)
	fillFolders(snap, direct)
	fillLocalCredential(snap)
	return snap
}

// fillFolders adds the folder list to a snapshot. A failure is reported in the
// snapshot instead of failing the whole render: the mail list is still useful.
func fillFolders(snap *Snapshot, sess *cli.Session) {
	list, err := sess.Folders(false)
	if err != nil {
		snap.FoldersWarning = err.Error()
		return
	}
	snap.FoldersCached = list.Cached
	snap.FoldersWarning = list.Warning
	for _, f := range list.Folders {
		snap.Folders = append(snap.Folders, SnapFolder{
			Name:        f.Name,
			SpecialUse:  f.SpecialUse,
			Messages:    f.Messages,
			Unseen:      f.Unseen,
			UIDValidity: f.UIDValidity,
			Source:      f.SpecialUseSource,
		})
	}
}

// demoFolders mirrors what the fake server holds, so the demo UI exercises the
// same code paths as a real account.
func demoFolders() []SnapFolder {
	return []SnapFolder{
		{Name: "INBOX", Messages: 4, Unseen: 3, UIDValidity: 1728000001},
		{Name: "Drafts", SpecialUse: "drafts", Messages: 0, UIDValidity: 1728000002, Source: "name"},
		{Name: "Sent", SpecialUse: "sent", Messages: 2, UIDValidity: 1728000003, Source: "name"},
		{Name: "Trash", SpecialUse: "trash", Messages: 1, UIDValidity: 1728000004, Source: "name"},
	}
}

func firstAccount(sess *cli.Session) string {
	if sess.Account != nil {
		return sess.Account.Email
	}
	return ""
}

// fillLocalCredential records the CLI-side credential backend.
func fillLocalCredential(snap *Snapshot) {
	res, err := config.NewResolver()
	if err != nil {
		return
	}
	be := res.Backend()
	snap.Credential = Credential{
		Kind:    string(be.Kind),
		Secure:  be.Secure(),
		Warning: be.Warning(),
		Reason:  be.Reason,
		Path:    be.Path,
	}
}

// fromSummaries converts mail summaries to snapshot rows, with a body preview
// for the first few messages so the reading pane has something to show.
func fromSummaries(sums []mail.Summary) []SnapMessage {
	out := make([]SnapMessage, 0, len(sums))
	for _, s := range sums {
		row := SnapMessage{
			UID:            s.UID,
			Subject:        s.Subject,
			FromName:       s.FromName,
			FromAddr:       s.FromAddr,
			Seen:           s.Seen,
			HasAttachments: s.HasAttachments,
			Size:           s.Size,
		}
		if !s.Date.IsZero() {
			row.Date = s.Date.Format(time.RFC3339)
		}
		out = append(out, row)
	}
	return out
}

// snapshotDir is $XDG_RUNTIME_DIR/dux-mail, falling back to a temp dir.
func snapshotDir() (string, error) {
	return filepath.Dir(mustSocketPath()), nil
}

func mustSocketPath() string {
	if p, err := ipc.SocketPathFor(); err == nil {
		return p
	}
	return filepath.Join(os.TempDir(), "dux-mail")
}

// defaultQMLPath returns the QML entry point.
//
// The installed layout wins: QML lives in the data directories, not inside the
// binary, so replacing a page or a theme never needs a rebuild. Only after the
// data directories are exhausted does it look next to the executable (a prefix
// install such as /opt) and finally in the current directory (a source
// checkout). DUXMAIL_QML overrides everything.
func defaultQMLPath() string {
	if env := os.Getenv("DUXMAIL_QML"); env != "" {
		return env
	}
	for _, c := range qmlCandidates() {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// qmlCandidates lists where Main.qml may live, in priority order.
func qmlCandidates() []string {
	var out []string

	// Installed layout: $XDG_DATA_DIRS/dux-mail/qml/Main.qml. The default is
	// the XDG fallback, so /usr/share/dux-mail/qml is found on any distro with
	// an XDG-conformant environment.
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if strings.TrimSpace(dataDirs) == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	for _, dir := range strings.Split(dataDirs, ":") {
		if dir == "" {
			continue
		}
		out = append(out, filepath.Join(dir, "dux-mail", "qml", "Main.qml"))
	}

	// Prefix installs and the build tree.
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		out = append(out,
			filepath.Join(dir, "qml", "Main.qml"),
			filepath.Join(dir, "..", "share", "dux-mail", "qml", "Main.qml"),
			filepath.Join(dir, "..", "qml", "Main.qml"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		out = append(out, filepath.Join(wd, "qml", "Main.qml"))
	}
	return out
}

// writeQuickshellConfig stages the QML tree next to a tiny Quickshell config.
//
// Quickshell only loads QML from inside the config folder and does not accept
// absolute or file:// imports, so the shipped tree is copied beside the
// snapshot (it is a few dozen kilobytes) and imported relatively. That keeps
// the installed /usr/share tree authoritative while satisfying the host.
func writeQuickshellConfig(entry, snapshot string) (string, error) {
	qmlDir := filepath.Dir(entry)
	stage := filepath.Join(filepath.Dir(snapshot), "qml")
	if err := os.RemoveAll(stage); err != nil {
		return "", err
	}
	if err := copyTree(qmlDir, stage); err != nil {
		return "", err
	}
	config := "// Generated by dmail ui: do not edit.\n" +
		"import QtQuick\n" +
		"import \".\"\n\n" +
		"Main {\n" +
		"    snapshotPath: " + strconv.Quote(snapshot) + "\n" +
		"}\n"
	wrapper := filepath.Join(stage, "ui-config.qml")
	if err := os.WriteFile(wrapper, []byte(config), 0o600); err != nil {
		return "", err
	}
	return wrapper, nil
}

// copyTree copies a directory recursively (files and directories only).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

// demoMessages is the fixture used by `dmail ui --demo`.
func demoMessages() []SnapMessage {
	return []SnapMessage{
		{UID: 3, Subject: "HTML only message", FromName: "王五", FromAddr: "wangwu@example.test",
			Date: "2025-11-30T11:05:00+08:00", Seen: false, Size: 296,
			Preview: "Hello HTML world."},
		{UID: 2, Subject: "带附件的邮件", FromName: "李四", FromAddr: "lisi@example.test",
			Date: "2025-11-30T10:45:00+08:00", Seen: false, HasAttachments: true, Size: 552,
			Preview: "附件说明：请查收报表。"},
		{UID: 1, Subject: "测试邮件一", FromName: "张三", FromAddr: "zhangsan@example.test",
			Date: "2025-11-30T09:15:00+08:00", Seen: false, Size: 210,
			Preview: "第一封测试邮件的正文。"},
		{UID: 4, Subject: "最旧的一封", FromName: "bot", FromAddr: "bot@example.test",
			Date: "2025-11-21T08:00:00+08:00", Seen: false, Size: 248,
			Preview: "Older message body."},
	}
}

// Launch runs the QML window. It is a variable so a test can substitute a stub:
// the real path enters a Qt event loop on the process's main thread and must
// never run inside a Go test binary.
var Launch = launch

// validateRenderer rejects unknown modes before any work is done, so
// `--renderer=bogus` is a usage error rather than a silent fallback.
func validateRenderer(mode string) error {
	for _, v := range rendererValues() {
		if mode == v {
			return nil
		}
	}
	return fmt.Errorf("%w: %q; valid values: %s", errUnknownRenderer, mode, strings.Join(rendererValues(), ", "))
}

// launch resolves the renderer and runs the window.
//
// The banner is deliberate: `renderer=<kind> (auto|forced) · <detail>` makes it
// obvious which runtime was used and whether the user asked for it, which is
// what makes A/B renderer debugging possible at all.
func launch(entry, snapshot, mode string, stdout, stderr io.Writer) int {
	plan, err := planRenderer(entry, snapshot, mode)
	if err != nil {
		fmt.Fprintf(stderr, "ui: renderer=%s: %v\n", mode, err)
		fmt.Fprintf(stderr, "ui: the snapshot is still available at %s\n", snapshot)
		return 1
	}

	how := "auto"
	if mode != rendererAuto {
		how = "forced"
	}
	fmt.Fprintf(stdout, "ui: renderer=%s (%s) · %s\n", plan.kind, how, plan.detail)

	if plan.kind == rendererDuxQt {
		// Qt6 refuses XMLHttpRequest against file:// unless this is set; the QML
		// layer reads its snapshot that way in both runtimes.
		_ = os.Setenv("QML_XHR_ALLOW_FILE_READ", "1")
		fmt.Fprintf(stdout, "ui: rendering %s with %s\n", entry, plan.detail)
		fmt.Fprintf(stdout, "ui: snapshot %s\n", snapshot)
		fmt.Fprintf(stdout, "ui: quickshell config %s\n", plan.config)
		return runDuxQt(duxQtArgv("dmail", plan.config))
	}
	return runWindow(plan.cmd, plan.kind, entry, snapshot, stdout, stderr)
}

// runWindow executes an external QML host with the snapshot environment.
func runWindow(cmd *exec.Cmd, name, entry, snapshot string, stdout, stderr io.Writer) int {
	// Qt6 refuses XMLHttpRequest against file:// unless this is set. The QML
	// layer reads its snapshot that way, so the permission must be granted
	// explicitly rather than relying on the runtime's default.
	cmd.Env = append(os.Environ(), "QML_XHR_ALLOW_FILE_READ=1")

	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = os.Stdin
	fmt.Fprintf(stdout, "ui: rendering %s with %s\n", entry, name)
	fmt.Fprintf(stdout, "ui: snapshot %s\n", snapshot)

	if err := cmd.Run(); err != nil {
		fmt.Fprintf(stderr, "ui: %s exited: %v\n", name, err)
		return 1
	}
	return 0
}

// renderDuxHost finds an external Quickshell host (dux-shell's binary or the
// quickshell package's qs). The generated config is the same one the
// in-process runtime uses, so both hosts behave identically.
func renderDuxHost(entry, snapshot string) (*exec.Cmd, string) {
	for _, name := range []string{"dux-qt-base", "qs"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		wrapper, werr := writeQuickshellConfig(entry, snapshot)
		if werr != nil {
			continue
		}
		return exec.Command(path, "-p", wrapper), name
	}
	return nil, ""
}

// renderCommand picks the fallback QML runtime (qml6 and friends).
//
// dux-qt-base is not looked up as an executable: it is a library and is used
// in-process when the binary was built with -tags duxqt. This function only
// covers the `qml` CLI contract: `<Main.qml> --data <snapshot>`.
func renderCommand(entry, snapshot string) (*exec.Cmd, string) {
	for _, name := range []string{"qml6", "qml", "qmlscene"} {
		if path, err := exec.LookPath(name); err == nil {
			return exec.Command(path, "-I", filepath.Dir(entry), entry, "--data", snapshot), name
		}
	}
	return nil, ""
}
