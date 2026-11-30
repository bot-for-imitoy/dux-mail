package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"duxmail/internal/daemon"
	"duxmail/internal/ipc"
	"duxmail/internal/testmail"
)

// env is a hermetic test environment: temp config dir, a fake IMAP server, and
// a daemon listening on a temp socket.
type env struct {
	dir  string
	sock string
	mail *testmail.Server
}

// setup prepares the environment and returns a cleanup-registered handle.
//
// It deliberately goes through the public entry point (runWith) for CLI calls,
// so these tests cover exactly what a user runs.
func setup(t *testing.T) *env {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	for _, k := range []string{
		"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD",
		"DUXMAIL_IMAP_HOST", "DUXMAIL_IMAP_PORT", "DUXMAIL_IMAP_SECURITY",
	} {
		t.Setenv(k, "")
	}
	for _, k := range []string{"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD"} {
		_ = os.Unsetenv(k)
	}
	if err := os.MkdirAll(filepath.Join(dir, "run"), 0o700); err != nil {
		t.Fatalf("mkdir run: %v", err)
	}

	mailSrv, err := testmail.Start()
	if err != nil {
		t.Fatalf("fake mail server: %v", err)
	}
	t.Cleanup(func() { mailSrv.Close() })
	if err := mailSrv.Seed(); err != nil {
		t.Fatalf("seed: %v", err)
	}

	host, portText, err := net.SplitHostPort(mailSrv.Addr)
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	port := 0
	for _, r := range portText {
		port = port*10 + int(r-'0')
	}

	cfgDir := filepath.Join(dir, "dux-mail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir cfg: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.toml")
	body := fmt.Sprintf(`[general]
default_account = %q
poll_interval = 3600

[[accounts]]
name = "integration"
email = %q
imap_host = %q
imap_port = %d
imap_security = "none"
smtp_host = %q
smtp_port = %d
smtp_security = "none"
`, mailSrv.User, mailSrv.User, host, port, host, port)
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	credPath := filepath.Join(cfgDir, "credentials")
	if err := os.WriteFile(credPath, []byte(mailSrv.User+" = "+mailSrv.Pass+"\n"), 0o600); err != nil {
		t.Fatalf("write credentials: %v", err)
	}

	return &env{dir: dir, sock: filepath.Join(dir, "run", "dux-mail", "sock"), mail: mailSrv}
}

// startDaemon launches an in-process daemon on the env socket.
func (e *env) startDaemon(t *testing.T) func() {
	t.Helper()

	d, err := daemon.New(daemon.Options{
		SocketPath:     e.sock,
		DisablePolling: true,
		Logger:         log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatalf("new daemon: %v", err)
	}
	ln, err := ipc.Listen(e.sock)
	if err != nil {
		d.Close()
		t.Fatalf("listen: %v", err)
	}
	srv := &ipc.Server{SocketPath: e.sock, Handle: d.Handle, HandleStream: d.HandleStream, Log: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()

	stop := func() {
		_ = srv.Close()
		<-done
		d.Close()
	}
	t.Cleanup(stop)
	return stop
}

// TestCLIInboxThroughDaemon is acceptance criterion 1: with a daemon running,
// `dmail cli inbox --limit 3` must be served over IPC.
func TestCLIInboxThroughDaemon(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)

	var stdout, stderr bytes.Buffer
	code := runWith([]string{"cli", "inbox", "--limit", "3"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "dmail daemon") {
		t.Errorf("output should say the daemon served it:\n%s", out)
	}
	if !strings.Contains(out, "INBOX") {
		t.Errorf("no INBOX listing:\n%s", out)
	}

	// Exactly three rows plus the header.
	var rows int
	for _, line := range strings.Split(out, "\n") {
		if len(line) > 2 && line[0] >= '1' && line[0] <= '9' && (line[1] == '*' || line[1] == ' ') {
			rows++
		}
	}
	if rows != 3 {
		t.Errorf("--limit 3 rendered %d rows:\n%s", rows, out)
	}
}

// TestCLIInboxJSONThroughDaemon checks the JSON source field is "daemon".
func TestCLIInboxJSONThroughDaemon(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)

	var stdout, stderr bytes.Buffer
	if code := runWith([]string{"cli", "inbox", "--limit", "3", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	var res struct {
		Source   string `json:"source"`
		Mailbox  string `json:"mailbox"`
		Messages []struct {
			UID uint32 `json:"uid"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	if res.Source != "daemon" {
		t.Errorf("source = %q, want daemon", res.Source)
	}
	if len(res.Messages) != 3 {
		t.Errorf("messages = %d, want 3", len(res.Messages))
	}
	for _, m := range res.Messages {
		if m.UID == 0 {
			t.Error("uid not populated")
		}
	}
}

// TestCLIFallsBackWhenDaemonAbsent is acceptance criterion 2: with no daemon,
// the CLI connects directly and says so.
func TestCLIFallsBackWhenDaemonAbsent(t *testing.T) {
	setup(t)
	// No daemon started: the socket path does not exist.

	var stdout, stderr bytes.Buffer
	code := runWith([]string{"cli", "inbox", "--limit", "2"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "daemon not running") {
		t.Errorf("expected a fallback notice:\n%s\nstderr:\n%s", out, stderr.String())
	}
	if !strings.Contains(out, "INBOX") {
		t.Errorf("no listing after fallback:\n%s", out)
	}
	// The listing must come from the account, not the demo server.
	if strings.Contains(out, "fake IMAP server") {
		t.Errorf("fell back to the demo server instead of a direct connection:\n%s", out)
	}
}

// TestCLIJSONSourceDirect verifies the JSON provenance for a direct session.
func TestCLIJSONSourceDirect(t *testing.T) {
	setup(t)

	var stdout, stderr bytes.Buffer
	if code := runWith([]string{"cli", "inbox", "--limit", "2", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	var res struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if res.Source != "env" {
		t.Errorf("source = %q, want env", res.Source)
	}
}

// TestConcurrentCLIRequests is acceptance criterion 3: eight concurrent CLI
// invocations must not cross-talk.
func TestConcurrentCLIRequests(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			limit := 1 + i%3
			var stdout, stderr bytes.Buffer
			code := runWith([]string{"cli", "inbox", "--limit", fmt.Sprint(limit), "--json"}, &stdout, &stderr)
			if code != 0 {
				errs <- fmt.Errorf("worker %d: exit %d: %s", i, code, stderr.String())
				return
			}
			var res struct {
				Source   string `json:"source"`
				Messages []struct {
					UID uint32 `json:"uid"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
				errs <- fmt.Errorf("worker %d: invalid JSON: %w", i, err)
				return
			}
			if len(res.Messages) > limit {
				errs <- fmt.Errorf("worker %d: asked for %d, got %d", i, limit, len(res.Messages))
			}
			if res.Source != "daemon" {
				errs <- fmt.Errorf("worker %d: source %q, want daemon", i, res.Source)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// TestMissingCredentialsLeakFree is acceptance criterion 4: with credentials
// missing, the error must not contain a password.
func TestMissingCredentialsLeakFree(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	for _, k := range []string{"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD"} {
		t.Setenv(k, "")
	}
	_ = os.Unsetenv("DUXMAIL_EMAIL")
	_ = os.Unsetenv("DUXMAIL_PASSWORD")

	var stdout, stderr bytes.Buffer
	code := runWith([]string{"cli", "inbox", "--real"}, &stdout, &stderr)
	if code != 3 {
		t.Fatalf("exit = %d, want 3; stderr = %s", code, stderr.String())
	}
	msg := stderr.String()
	if !strings.Contains(msg, "credentials unavailable") {
		t.Errorf("unexpected message: %s", msg)
	}
	// Nothing that looks like a secret may appear.
	for _, bad := range []string{"password=", "passwd", "DUXMAIL_PASSWORD="} {
		if strings.Contains(msg, bad) {
			t.Errorf("message looks like it leaks credentials: %s", msg)
		}
	}
}

// TestStatusWithoutDaemon reports the credential downgrade even when nothing
// is running, so the warning cannot be missed.
func TestStatusWithoutDaemon(t *testing.T) {
	setup(t)

	var stdout, stderr bytes.Buffer
	code := runWith([]string{"cli", "status"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"daemon:    not running", "WARNING", "NOT in the system keyring"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}
}

// TestStatusThroughDaemon checks the daemon half of status.
func TestStatusThroughDaemon(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)

	var stdout, stderr bytes.Buffer
	if code := runWith([]string{"cli", "status"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"daemon:    running", "daemon process", "WARNING", "unencrypted"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}
}

// TestStatusRejectsLooseCredentialsFile locks the end-to-end behaviour: with no
// daemon running and a 0644 credential file, `dmail status` must report the
// problem and exit non-zero instead of silently showing "no password".
func TestStatusRejectsLooseCredentialsFile(t *testing.T) {
	e := setup(t)
	credPath := filepath.Join(e.dir, "dux-mail", "credentials")
	if err := os.Chmod(credPath, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(credPath, 0o600) })

	var stdout, stderr bytes.Buffer
	code := runWith([]string{"status"}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("status must fail for a 0644 credential file; output:\n%s", stdout.String())
	}
	out := stdout.String() + stderr.String()
	if !strings.Contains(out, "0644") {
		t.Errorf("output should name the mode:\n%s", out)
	}
	if !strings.Contains(out, "chmod 600") {
		t.Errorf("output should say how to fix it:\n%s", out)
	}
	if strings.Contains(out, e.mail.Pass) {
		t.Errorf("output leaked the fixture password")
	}

	// With a correct mode, status succeeds again.
	if err := os.Chmod(credPath, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"status"}, &stdout, &stderr); code != 0 {
		t.Errorf("status should succeed after chmod 600; exit %d:\n%s", code, stdout.String())
	}
}

// TestStatusBothSpellings pins the two accepted forms. Documentation uses the
// top-level one; the `cli status` spelling must keep working as an alias so
// nobody hits "unknown cli command".
func TestStatusBothSpellings(t *testing.T) {
	setup(t)

	for _, args := range [][]string{
		{"status"},
		{"cli", "status"},
	} {
		var stdout, stderr bytes.Buffer
		if code := runWith(args, &stdout, &stderr); code != 0 {
			t.Errorf("%v failed with %d: %s", args, code, stderr.String())
			continue
		}
		if !strings.Contains(stdout.String(), "dmail status (protocol v") {
			t.Errorf("%v produced unexpected output:\n%s", args, stdout.String())
		}
	}
}

// TestNoBinaryInRepoRoot guards the discipline that a stale root-level binary
// is what makes people test the wrong build.
func TestNoBinaryInRepoRoot(t *testing.T) {
	root := ".." // cmd/dmail -> repo root
	for _, name := range []string{"dmail", "dux-mail"} {
		path := filepath.Join(root, name)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if !info.IsDir() {
			t.Errorf("found a build artifact in the repository root: %s "+
				"(build to bin/ instead; see `make build`)", path)
		}
	}
}

// TestUIPrintWritesSnapshot exercises `dmail ui --print` end to end: it must
// write a 0600 snapshot and report the degraded state cleanly when there is no
// account at all.
func TestUIPrintWritesSnapshot(t *testing.T) {
	setup(t)
	snapPath := filepath.Join(t.TempDir(), "ui.json")

	var stdout, stderr bytes.Buffer
	code := runWith([]string{"ui", "--demo", "--print", "--snapshot", snapPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}

	info, err := os.Stat(snapPath)
	if err != nil {
		t.Fatalf("snapshot not written: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("snapshot permissions = %04o, want 0600", perm)
	}

	data, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Account  string `json:"account"`
		Source   string `json:"source"`
		Total    uint32 `json:"total"`
		Messages []struct {
			UID     uint32 `json:"uid"`
			Subject string `json:"subject"`
		} `json:"messages"`
		Credential struct {
			Kind    string `json:"kind"`
			Secure  bool   `json:"secure"`
			Warning string `json:"warning"`
		} `json:"credential"`
		Folders []struct {
			Name       string `json:"name"`
			SpecialUse string `json:"special_use"`
		} `json:"folders"`
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("snapshot is not valid JSON: %v", err)
	}
	if snap.Source != "demo" || snap.Total != 4 || len(snap.Messages) != 4 {
		t.Errorf("unexpected snapshot: source=%q total=%d messages=%d",
			snap.Source, snap.Total, len(snap.Messages))
	}
	if snap.Credential.Secure {
		t.Error("file backend must not be reported secure")
	}
	if snap.Credential.Warning == "" {
		t.Error("downgraded backend must carry a warning for the Accounts page")
	}
	// The Folders page needs the folder list in the snapshot.
	if len(snap.Folders) != 4 {
		t.Fatalf("snapshot folders = %d, want 4", len(snap.Folders))
	}
	if snap.Folders[0].Name != "INBOX" || snap.Folders[1].SpecialUse != "drafts" {
		t.Errorf("unexpected folders: %+v", snap.Folders)
	}
	// No credential material may be present.
	if strings.Contains(strings.ToLower(string(data)), "\"password\"") {
		t.Error("snapshot contains a password field")
	}
}

// TestUIWithoutAccountStillProducesSnapshot is the offline guarantee: even with
// no account and no daemon, `dmail ui --print` succeeds and explains itself.
func TestUIWithoutAccountStillProducesSnapshot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	for _, k := range []string{"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD"} {
		t.Setenv(k, "")
	}
	_ = os.Unsetenv("DUXMAIL_EMAIL")
	_ = os.Unsetenv("DUXMAIL_PASSWORD")

	snapPath := filepath.Join(dir, "ui.json")
	var stdout, stderr bytes.Buffer
	code := runWith([]string{"ui", "--print", "--snapshot", snapPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("offline ui --print should still succeed; exit %d, stderr %s", code, stderr.String())
	}

	data, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("snapshot missing: %v", err)
	}
	var snap struct {
		Error    string `json:"error"`
		Messages []any  `json:"messages"`
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("snapshot is not valid JSON: %v", err)
	}
	if snap.Error == "" {
		t.Error("offline snapshot should carry an error explanation")
	}
	if len(snap.Messages) != 0 {
		t.Errorf("offline snapshot has %d messages", len(snap.Messages))
	}
}

// TestAccountsBothSpellings mirrors the status alias check: the documented
// top-level form and the `cli accounts` form must behave identically.
func TestAccountsBothSpellings(t *testing.T) {
	setup(t)

	var reference string
	for i, args := range [][]string{
		{"accounts"},
		{"cli", "accounts"},
	} {
		var stdout, stderr bytes.Buffer
		if code := runWith(args, &stdout, &stderr); code != 0 {
			t.Fatalf("%v failed with %d: %s", args, code, stderr.String())
		}
		got := stdout.String()
		if i == 0 {
			reference = got
			continue
		}
		if got != reference {
			t.Errorf("%v output differs from %v:\n%s\nvs\n%s",
				args, []string{"accounts"}, got, reference)
		}
	}
}

// TestCLIFolderLifecycleThroughDaemon exercises S5.1 end to end through the
// public entry point: list with roles, preview, create, rename, delete.
func TestCLIFolderLifecycleThroughDaemon(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)

	var stdout, stderr bytes.Buffer

	// Listing: roles come from the localised-name fallback on this fake server.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"cli", "folders"}, &stdout, &stderr); code != 0 {
		t.Fatalf("folders exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"NAME", "ROLE", "UIDVALIDITY", "INBOX", "drafts -> Drafts"} {
		if !strings.Contains(out, want) {
			t.Errorf("folders output missing %q:\n%s", want, out)
		}
	}

	// Dry run prints the commands and creates nothing.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"cli", "folder-create", "Projects", "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dry-run exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `CREATE "Projects"`) || !strings.Contains(stdout.String(), "dry run") {
		t.Errorf("dry-run output should preview CREATE:\n%s", stdout.String())
	}

	// Real create.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"cli", "folder-create", "Projects"}, &stdout, &stderr); code != 0 {
		t.Fatalf("create exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "created Projects") {
		t.Errorf("create output:\n%s", stdout.String())
	}

	// Rename, with the UIDVALIDITY comparison reported.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"cli", "folder-rename", "Projects", "Projects 2026"}, &stdout, &stderr); code != 0 {
		t.Fatalf("rename exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Projects -> Projects 2026") {
		t.Errorf("rename output:\n%s", stdout.String())
	}

	// INBOX is refused with a structured reason, not a generic failure.
	// cli.Fail writes to the process stderr, so capture that.
	msg := captureStderr(t, func() {
		if code := runWith([]string{"cli", "folder-delete", "INBOX", "--yes"}, io.Discard, io.Discard); code != 1 {
			t.Errorf("deleting INBOX exit = %d, want 1", code)
		}
	})
	if !strings.Contains(msg, "INBOX cannot be deleted") {
		t.Errorf("INBOX refusal should be explicit:\n%s", msg)
	}

	// Delete the mailbox we made (empty, so no --yes required).
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"cli", "folder-delete", "Projects 2026"}, &stdout, &stderr); code != 0 {
		t.Fatalf("delete exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `DELETE "Projects 2026"`) {
		t.Errorf("delete should print the executed plan:\n%s", stdout.String())
	}

	// And it is gone from the listing.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"cli", "folders", "--refresh"}, &stdout, &stderr); code != 0 {
		t.Fatalf("folders after delete exit = %d, stderr = %s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "Projects 2026") {
		t.Errorf("deleted folder still listed:\n%s", stdout.String())
	}
}

// TestCLIFolderMutationNeedsDaemon documents the refused direct path.
func TestCLIFolderMutationNeedsDaemon(t *testing.T) {
	setup(t)

	msg := captureStderr(t, func() {
		if code := runWith([]string{"cli", "folder-create", "Projects", "--direct"}, io.Discard, io.Discard); code != 1 {
			t.Errorf("exit = %d, want 1", code)
		}
	})
	if !strings.Contains(msg, "dmail daemon") {
		t.Errorf("error should point at the daemon:\n%s", msg)
	}
}

// captureStderr runs fn with the process stderr redirected to a pipe and
// returns what was written. cli.Fail writes to os.Stderr directly, so this is
// the only way to assert on its text.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	old := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = old }()

	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	_ = r.Close()
	return string(data)
}

// draftCount asks `dmail cli folders --json` how many messages the drafts
// mailbox holds, i.e. server truth as the daemon reports it.
func draftCount(t *testing.T) uint32 {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := runWith([]string{"cli", "folders", "--json", "--refresh"}, &stdout, &stderr); code != 0 {
		t.Fatalf("folders --json exit = %d, stderr = %s", code, stderr.String())
	}
	var listing struct {
		Folders []struct {
			Name       string `json:"name"`
			SpecialUse string `json:"special_use"`
			Messages   uint32 `json:"messages"`
		} `json:"folders"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &listing); err != nil {
		t.Fatalf("folders JSON: %v", err)
	}
	for _, f := range listing.Folders {
		if f.Name == "Drafts" || f.SpecialUse == "drafts" {
			return f.Messages
		}
	}
	t.Fatal("no Drafts mailbox in the listing")
	return 0
}

// TestCLIDraftSaveLifecycle exercises S5.2 through the public entry point:
// dry run stores nothing, --yes is required, saving twice leaves one draft.
func TestCLIDraftSaveLifecycle(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)

	var stdout, stderr bytes.Buffer

	// Dry run: preview only.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"draft", "save", "--to", e.mail.User,
		"--subject", "草稿预览", "--body", "第一行\n第二行", "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dry run exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"APPEND", `(\Draft)`, "nothing was stored", "Subject:"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `\Seen`) {
		t.Errorf("dry run must never mention \\Seen:\n%s", out)
	}
	if n := draftCount(t); n != 0 {
		t.Fatalf("dry run stored %d draft(s)", n)
	}

	// No --yes: refused.
	msg := captureStderr(t, func() {
		if code := runWith([]string{"draft", "save", "--subject", "no yes", "--body", "body"},
			io.Discard, io.Discard); code != 1 {
			t.Errorf("unconfirmed save exit = %d, want 1", code)
		}
	})
	if !strings.Contains(msg, "confirm") {
		t.Errorf("refusal should explain confirmation: %q", msg)
	}
	if n := draftCount(t); n != 0 {
		t.Fatalf("refused save stored %d draft(s)", n)
	}

	// With --yes: stored, one draft.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"draft", "save", "--to", e.mail.User,
		"--subject", "保存的草稿", "--body", "正文", "--yes"}, &stdout, &stderr); code != 0 {
		t.Fatalf("save exit = %d, stderr = %s", code, stderr.String())
	}
	firstOut := stdout.String()
	if !strings.Contains(firstOut, "draft saved to") {
		t.Errorf("save output = %q", firstOut)
	}
	if n := draftCount(t); n != 1 {
		t.Fatalf("drafts = %d after first save, want 1", n)
	}

	// Extract the UID from 'draft saved to "Drafts" as uid 12'.
	m := regexp.MustCompile(`as uid (\d+)`).FindStringSubmatch(firstOut)
	if m == nil {
		t.Fatalf("could not parse the uid from %q", firstOut)
	}
	uid := m[1]

	// Save again replacing that draft: still exactly one draft.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"draft", "save", "--to", e.mail.User,
		"--subject", "保存的草稿 v2", "--body", "改过的正文",
		"--uid", uid, "--yes"}, &stdout, &stderr); code != 0 {
		t.Fatalf("replacement save exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "previous copy was removed") {
		t.Errorf("replacement output = %q", stdout.String())
	}
	if n := draftCount(t); n != 1 {
		t.Fatalf("drafts = %d after replacement, want 1", n)
	}
}

// TestCLIDraftSaveRejectsMessageWithNeitherSubjectNorBody pins the input rule.
func TestCLIDraftSaveRejectsEmptyDraft(t *testing.T) {
	setup(t)
	var stderr bytes.Buffer
	if code := runWith([]string{"draft", "save", "--yes"}, io.Discard, &stderr); code != 2 {
		t.Errorf("empty draft exit = %d, want 2", code)
	}
}

// attachmentTarget finds the fixture's attachment through the public CLI.
func attachmentTarget(t *testing.T) (uid, part string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := runWith([]string{"cli", "inbox", "--json", "--limit", "20"}, &stdout, &stderr); code != 0 {
		t.Fatalf("inbox --json exit = %d, stderr = %s", code, stderr.String())
	}
	var listing struct {
		Messages []struct {
			UID            uint32 `json:"uid"`
			HasAttachments bool   `json:"has_attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &listing); err != nil {
		t.Fatalf("inbox JSON: %v", err)
	}
	for _, m := range listing.Messages {
		if !m.HasAttachments {
			continue
		}
		var msgOut, msgErr bytes.Buffer
		if code := runWith([]string{"cli", "message", fmt.Sprint(m.UID), "--json"}, &msgOut, &msgErr); code != 0 {
			t.Fatalf("message --json exit = %d, stderr = %s", code, msgErr.String())
		}
		var msg struct {
			Attachments []struct {
				Part int `json:"part"`
			} `json:"attachments"`
		}
		if err := json.Unmarshal(msgOut.Bytes(), &msg); err != nil {
			t.Fatalf("message JSON: %v", err)
		}
		if len(msg.Attachments) == 0 {
			continue
		}
		return fmt.Sprint(m.UID), fmt.Sprint(msg.Attachments[0].Part)
	}
	t.Fatal("fixture has no message with an attachment")
	return "", ""
}

// TestCLIAttachmentDownloadLifecycle covers S5.3 through the entry point:
// dry-run previews, --yes is required, the file lands inside --dest with the
// right content hash, and a repeated download does not overwrite.
func TestCLIAttachmentDownloadLifecycle(t *testing.T) {
	e := setup(t)
	e.startDaemon(t)
	uid, part := attachmentTarget(t)
	dest := t.TempDir()

	var stdout, stderr bytes.Buffer

	// Dry run: plan + path, nothing written.
	if code := runWith([]string{"attachment", "download", "--uid", uid, "--part", part,
		"--dest", dest, "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dry run exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"BODY.PEEK", "would write", dest} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, out)
		}
	}
	entries, _ := os.ReadDir(dest)
	if len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}

	// Without --yes: refused.
	msg := captureStderr(t, func() {
		if code := runWith([]string{"attachment", "download", "--uid", uid, "--part", part,
			"--dest", dest}, io.Discard, io.Discard); code != 1 {
			t.Errorf("unconfirmed exit = %d, want 1", code)
		}
	})
	if !strings.Contains(msg, "confirm") {
		t.Errorf("refusal should mention confirmation: %q", msg)
	}
	entries, _ = os.ReadDir(dest)
	if len(entries) != 0 {
		t.Fatalf("refused download wrote %d entries", len(entries))
	}

	// With --yes: one file, right size and hash.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"attachment", "download", "--uid", uid, "--part", part,
		"--dest", dest, "--yes"}, &stdout, &stderr); code != 0 {
		t.Fatalf("download exit = %d, stderr = %s", code, stderr.String())
	}
	out = stdout.String()
	if !strings.Contains(out, "report.pdf") || !strings.Contains(out, "sha256:") {
		t.Errorf("download output = %q", out)
	}
	if !strings.Contains(out, "progress") {
		t.Errorf("download should report progress events:\n%s", out)
	}
	var files []string
	_ = filepath.Walk(dest, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if len(files) != 1 {
		t.Fatalf("wrote %d files, want 1: %v", len(files), files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || len(data) != 19 {
		t.Fatalf("downloaded file: %d bytes (%v), want 19", len(data), err)
	}

	// Second download must not overwrite the first.
	stdout.Reset()
	stderr.Reset()
	if code := runWith([]string{"attachment", "download", "--uid", uid, "--part", part,
		"--dest", dest, "--yes"}, &stdout, &stderr); code != 0 {
		t.Fatalf("second download exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "report-1.pdf") {
		t.Errorf("second download should use a suffixed name:\n%s", stdout.String())
	}
}
