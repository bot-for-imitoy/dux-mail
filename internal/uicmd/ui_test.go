package uicmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDemoSnapshot(t *testing.T) {
	snap := BuildSnapshot(true, 10, false)

	if snap.Source != "demo" {
		t.Errorf("source = %q, want demo", snap.Source)
	}
	if len(snap.Messages) != 4 {
		t.Fatalf("messages = %d, want 4", len(snap.Messages))
	}
	if snap.Total != 4 {
		t.Errorf("total = %d, want 4", snap.Total)
	}
	if snap.Mailbox != "INBOX" {
		t.Errorf("mailbox = %q", snap.Mailbox)
	}
	// Newest first: the demo data is ordered by descending date.
	if snap.Messages[0].UID != 3 {
		t.Errorf("first uid = %d, want 3", snap.Messages[0].UID)
	}
	// Attachments must survive into the snapshot.
	var attached bool
	for _, m := range snap.Messages {
		if m.HasAttachments {
			attached = true
		}
		if m.Date == "" {
			t.Errorf("message %d has no date", m.UID)
		}
	}
	if !attached {
		t.Error("demo snapshot should include an attachment message")
	}
}

func TestDemoSnapshotReportsCredentialBackend(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	t.Setenv("DUXMAIL_PASSWORD", "")
	_ = os.Unsetenv("DUXMAIL_PASSWORD")

	snap := BuildSnapshot(true, 5, false)
	if snap.Credential.Kind != "file" {
		t.Errorf("credential kind = %q, want file", snap.Credential.Kind)
	}
	if snap.Credential.Secure {
		t.Error("file backend must not be reported secure")
	}
	if snap.Credential.Warning == "" {
		t.Error("downgraded backend must carry a warning")
	}
}

func TestSnapshotIsJSONSerialisable(t *testing.T) {
	snap := BuildSnapshot(true, 5, false)
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Field names are a contract with the QML layer.
	for _, want := range []string{
		`"account"`, `"mailbox"`, `"total"`, `"source"`, `"daemon_running"`,
		`"credential"`, `"messages"`, `"has_attachments"`, `"preview"`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("snapshot JSON missing %s", want)
		}
	}
	// No secret may ever appear.
	if strings.Contains(strings.ToLower(string(raw)), "password\"") {
		t.Errorf("snapshot contains a password field:\n%s", raw)
	}

	var back Snapshot
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(back.Messages) != len(snap.Messages) {
		t.Errorf("round trip lost messages: %d vs %d", len(back.Messages), len(snap.Messages))
	}
}

// TestSnapshotWithoutAccountIsOffline is the degraded path: with no config and
// no daemon, the snapshot must still be valid and carry an explanation.
func TestSnapshotWithoutAccountIsOffline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	for _, k := range []string{"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD"} {
		t.Setenv(k, "")
	}
	_ = os.Unsetenv("DUXMAIL_EMAIL")
	_ = os.Unsetenv("DUXMAIL_PASSWORD")

	snap := BuildSnapshot(false, 5, false)

	if snap.Error == "" {
		t.Fatal("offline snapshot should explain why it has no mail")
	}
	if len(snap.Messages) != 0 {
		t.Errorf("offline snapshot has %d messages", len(snap.Messages))
	}
	if snap.DaemonRunning {
		t.Error("no daemon was started, so daemon_running must be false")
	}
	// It must still be encodable: the QML side always receives valid JSON.
	if _, err := json.Marshal(snap); err != nil {
		t.Errorf("offline snapshot is not serialisable: %v", err)
	}
}

func TestDefaultQMLPathFindsRepoEntry(t *testing.T) {
	// Tests run from internal/uicmd, so the repo's qml/Main.qml is two levels up.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(wd, "..", ".."))

	path := defaultQMLPath()
	if path == "" {
		t.Fatal("defaultQMLPath found nothing")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("defaultQMLPath returned a missing file: %v", err)
	}
	if filepath.Base(path) != "Main.qml" {
		t.Errorf("path = %q, want Main.qml", path)
	}
}

func TestDefaultQMLPathHonoursEnv(t *testing.T) {
	t.Setenv("DUXMAIL_QML", "/custom/Main.qml")
	if got := defaultQMLPath(); got != "/custom/Main.qml" {
		t.Errorf("got %q, want the override", got)
	}
}

func TestRenderCommandFallsBackToQML(t *testing.T) {
	cmd, name := renderCommand("/tmp/Main.qml", "/tmp/snap.json")
	if cmd == nil {
		t.Skip("no QML runtime installed on this machine")
	}
	if name == "" {
		t.Error("renderer name must not be empty")
	}
	// dux-qt-base (Quickshell) gets a generated config instead of arguments,
	// so the entry point and snapshot live in the file, not in argv.
	if name == "dux-qt-base" {
		data, err := os.ReadFile(cmd.Args[len(cmd.Args)-1])
		if err != nil {
			t.Fatalf("read generated config: %v", err)
		}
		if !strings.Contains(string(data), "/tmp/Main.qml") &&
			!strings.Contains(string(data), `import "file:///tmp"`) {
			t.Errorf("config does not reference the entry point:\n%s", data)
		}
		if !strings.Contains(string(data), "/tmp/snap.json") {
			t.Errorf("config does not pass the snapshot:\n%s", data)
		}
		return
	}
	joined := strings.Join(cmd.Args, " ")
	if !strings.Contains(joined, "/tmp/Main.qml") {
		t.Errorf("command does not reference the entry point: %s", joined)
	}
	if !strings.Contains(joined, "/tmp/snap.json") {
		t.Errorf("command does not pass the snapshot: %s", joined)
	}
}

// TestDefaultQMLPathPrefersDataDir pins the installed layout: QML ships in
// /usr/share/dux-mail/qml, so the data directories must win over the source
// tree fallback. This is what lets a theme update replace a file without a
// rebuild, and what makes the packaged binary work from /usr/bin.
func TestDefaultQMLPathPrefersDataDir(t *testing.T) {
	prefix := t.TempDir()
	qmlDir := filepath.Join(prefix, "dux-mail", "qml")
	if err := os.MkdirAll(qmlDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	entry := filepath.Join(qmlDir, "Main.qml")
	if err := os.WriteFile(entry, []byte("// installed entry\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	t.Setenv("DUXMAIL_QML", "")
	t.Setenv("XDG_DATA_DIRS", prefix+":/nonexistent/share")

	if got := defaultQMLPath(); got != entry {
		t.Errorf("defaultQMLPath() = %q, want the data-dir entry %q", got, entry)
	}

	// The data directory must be the first candidate, so an installed QML tree
	// always wins over a source checkout that happens to be the cwd.
	candidates := qmlCandidates()
	if len(candidates) == 0 || candidates[0] != entry {
		t.Errorf("qmlCandidates()[0] = %q, want the data-dir entry %q", candidates, entry)
	}
}

// TestDefaultQMLPathSkipsDirectories guards against a directory named Main.qml
// being handed to the QML runtime.
func TestDefaultQMLPathSkipsDirectories(t *testing.T) {
	prefix := t.TempDir()
	if err := os.MkdirAll(filepath.Join(prefix, "dux-mail", "qml", "Main.qml"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Setenv("DUXMAIL_QML", "")
	t.Setenv("XDG_DATA_DIRS", prefix)
	if got := defaultQMLPath(); got != "" && filepath.Base(got) == "Main.qml" {
		if st, err := os.Stat(got); err == nil && st.IsDir() {
			t.Errorf("defaultQMLPath returned the directory %q", got)
		}
	}
}
