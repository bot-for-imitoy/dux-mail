package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// foldersConfig writes a config.toml and returns its path.
func foldersConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestFoldersCacheRoundTrip(t *testing.T) {
	path := foldersConfig(t, `
[general]
default_account = "bot@example.test"

[[accounts]]
email = "bot@example.test"
`)
	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("resolver: %v", err)
	}

	if _, ok := res.Folders("bot@example.test"); ok {
		t.Error("cache should be empty before anything is stored")
	}

	fc := &FolderCache{Drafts: "Drafts", Sent: "Sent"}
	fc.Mailboxes = map[string]MailboxCache{
		"INBOX": {UIDValidity: 1728000000, Messages: 4, SpecialUse: ""},
	}
	if err := res.SaveFolders("Bot@Example.Test", fc); err != nil {
		t.Fatalf("save folders: %v", err)
	}

	// Case-insensitive account keys: the daemon may hand us either spelling.
	got, ok := res.Folders("bot@example.test")
	if !ok {
		t.Fatal("cache missing after save")
	}
	if got.Drafts != "Drafts" || got.Sent != "Sent" {
		t.Errorf("roles = %+v, want Drafts/Sent", got)
	}
	if got.Mailboxes["INBOX"].UIDValidity != 1728000000 {
		t.Errorf("INBOX uidvalidity = %d, want 1728000000", got.Mailboxes["INBOX"].UIDValidity)
	}

	// The value must survive a reload from disk, in a hand-editable shape.
	res2, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("reload resolver: %v", err)
	}
	reloaded, ok := res2.Folders("bot@example.test")
	if !ok {
		t.Fatal("cache did not survive a reload")
	}
	if reloaded.Mailboxes["INBOX"].Messages != 4 {
		t.Errorf("reloaded INBOX messages = %d, want 4", reloaded.Mailboxes["INBOX"].Messages)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	text := string(data)
	for _, want := range []string{`[folders."bot@example.test"]`, `drafts = "Drafts"`, `[folders."bot@example.test".mailboxes.INBOX]`, `uid_validity = 1728000000`} {
		if !strings.Contains(text, want) {
			t.Errorf("config.toml is missing %q:\n%s", want, text)
		}
	}
}

func TestFoldersCacheHandEdited(t *testing.T) {
	// A hand-written file is the documented override path: a provider whose
	// folder names defeat the fallback can be corrected without code changes.
	path := foldersConfig(t, `
[[accounts]]
email = "bot@example.test"

[folders."bot@example.test"]
drafts = "Entwürfe"
trash = "Papierkorb"
`)
	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("resolver: %v", err)
	}
	fc, ok := res.Folders("bot@example.test")
	if !ok {
		t.Fatal("hand-written cache not loaded")
	}
	if fc.Drafts != "Entwürfe" || fc.Trash != "Papierkorb" {
		t.Errorf("hand-edited roles = %+v", fc)
	}
	if roles := fc.Roles(); len(roles) != 2 || roles[0].Role != "drafts" {
		t.Errorf("Roles() = %+v, want drafts then trash", roles)
	}
}

func TestForgetMailbox(t *testing.T) {
	path := foldersConfig(t, `
[[accounts]]
email = "bot@example.test"
`)
	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("resolver: %v", err)
	}
	fc := &FolderCache{Drafts: "Drafts"}
	fc.Mailboxes = map[string]MailboxCache{
		"Drafts": {UIDValidity: 7},
		"INBOX":  {UIDValidity: 9},
	}
	if err := res.SaveFolders("bot@example.test", fc); err != nil {
		t.Fatalf("save: %v", err)
	}

	changed, err := res.ForgetMailbox("bot@example.test", "Drafts")
	if err != nil {
		t.Fatalf("forget: %v", err)
	}
	if !changed {
		t.Error("ForgetMailbox reported no change for an existing mailbox")
	}
	changed, err = res.ForgetMailbox("bot@example.test", "Missing")
	if err != nil {
		t.Fatalf("forget missing: %v", err)
	}
	if changed {
		t.Error("ForgetMailbox reported a change for a missing mailbox")
	}

	got, _ := res.Folders("bot@example.test")
	if _, still := got.Mailboxes["Drafts"]; still {
		t.Error("Drafts still cached after Forgetting")
	}
	if _, ok := got.Mailboxes["INBOX"]; !ok {
		t.Error("INBOX was dropped along with the unrelated folder")
	}
}
