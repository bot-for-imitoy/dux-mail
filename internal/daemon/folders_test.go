package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"duxmail/internal/ipc"
)

// callErr returns the structured RemoteError code, or fails the test.
func callErr(t *testing.T, err error) *ipc.RemoteError {
	t.Helper()
	var remote *ipc.RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected a structured IPC error, got %v", err)
	}
	return remote
}

// configText reads the fixture's config.toml, which is where the folder cache
// must land.
func configText(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "dux-mail", "config.toml"))
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	return string(data)
}

func TestFoldersListOverIPC(t *testing.T) {
	f := newFixture(t, nil)

	var out ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &out); err != nil {
		t.Fatalf("folders.list: %v", err)
	}
	if out.Cached {
		t.Error("a reachable server must not be answered from cache")
	}
	if len(out.Folders) != 4 {
		t.Fatalf("folders = %d, want 4: %+v", len(out.Folders), out.Folders)
	}
	if out.Folders[0].Name != "INBOX" {
		t.Errorf("first folder = %q, want INBOX", out.Folders[0].Name)
	}
	// The fake server advertises no SPECIAL-USE, so this is the name fallback.
	if out.Special.Drafts != "Drafts" {
		t.Errorf("special.drafts = %q, want Drafts", out.Special.Drafts)
	}
	var inbox ipc.FolderInfo
	for _, folder := range out.Folders {
		if folder.Name == "INBOX" {
			inbox = folder
		}
	}
	if inbox.Messages != 4 || inbox.UIDValidity == 0 {
		t.Errorf("INBOX = %+v, want 4 messages and a UIDVALIDITY", inbox)
	}

	// The result must be cached in config.toml, in a hand-editable shape.
	text := configText(t, f.Dir)
	for _, want := range []string{`[folders.`, `[folders.`, `.mailboxes.INBOX]`, `uid_validity = `} {
		if !strings.Contains(text, want) {
			t.Errorf("config.toml is missing %q:\n%s", want, text)
		}
	}
}

func TestFoldersListCacheFallbackAndRefresh(t *testing.T) {
	f := newFixture(t, nil)

	var warm ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &warm); err != nil {
		t.Fatalf("warm folders.list: %v", err)
	}

	// Kill the upstream: the daemon should serve the cache, not fail. Closing
	// the listener twice is expected (the server already owns it), so only the
	// outcome matters.
	_ = f.Mail.Close()
	f.Daemon.dropSession(f.Mail.User)

	var offline ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &offline); err != nil {
		t.Fatalf("offline folders.list should fall back to cache: %v", err)
	}
	if !offline.Cached {
		t.Error("expected cached=true when the server is gone")
	}
	if offline.Warning == "" {
		t.Error("a cached answer must explain itself in warning")
	}
	if len(offline.Folders) != len(warm.Folders) {
		t.Errorf("cached folders = %d, want %d", len(offline.Folders), len(warm.Folders))
	}

	// refresh=true means "insist on server truth": no silent cache.
	_, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{Refresh: true}, nil)
	if err == nil {
		t.Fatal("refresh=true should fail when the server is unreachable")
	}
	if code := callErr(t, err).Code; code == "" {
		t.Error("refresh failure must carry a structured code")
	}
}

func TestFolderCreateAndDryRun(t *testing.T) {
	f := newFixture(t, nil)

	// Dry run: prints the plan, changes nothing.
	var dry ipc.FolderMutationData
	if _, err := f.Client.Call(ipc.MethodFoldersCreate, ipc.FoldersCreateParams{
		Name: "Projects", DryRun: true,
	}, &dry); err != nil {
		t.Fatalf("folders.create dry run: %v", err)
	}
	if !dry.DryRun || len(dry.Plan) == 0 {
		t.Fatalf("dry run = %+v, want dry_run with a plan", dry)
	}
	if !strings.Contains(strings.Join(dry.Plan, "\n"), `CREATE "Projects"`) {
		t.Errorf("plan = %v, want a CREATE line", dry.Plan)
	}
	if !strings.Contains(configText(t, f.Dir), "mailboxes.") {
		t.Log("config cache is written by list/create; create dry-run must not need it")
	}
	var afterDry ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &afterDry); err != nil {
		t.Fatalf("list after dry run: %v", err)
	}
	for _, folder := range afterDry.Folders {
		if folder.Name == "Projects" {
			t.Fatal("dry run created the mailbox")
		}
	}

	// Real create.
	var made ipc.FolderMutationData
	if _, err := f.Client.Call(ipc.MethodFoldersCreate, ipc.FoldersCreateParams{Name: "Projects"}, &made); err != nil {
		t.Fatalf("folders.create: %v", err)
	}
	if made.UIDValidityAfter == 0 {
		t.Error("create should report the new mailbox's UIDVALIDITY")
	}
	var list ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &list); err != nil {
		t.Fatalf("list after create: %v", err)
	}
	found := false
	for _, folder := range list.Folders {
		if folder.Name == "Projects" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Projects missing after create: %+v", list.Folders)
	}
}

func TestRenameINBOXRefused(t *testing.T) {
	f := newFixture(t, nil)
	for _, p := range []ipc.FoldersRenameParams{
		{From: "INBOX", To: "Archive"},
		{From: "inbox", To: "Archive"},
		{From: "Drafts", To: "INBOX"},
	} {
		_, err := f.Client.Call(ipc.MethodFoldersRename, p, nil)
		if err == nil {
			t.Fatalf("rename %s -> %s should be refused", p.From, p.To)
		}
		if code := callErr(t, err).Code; code != ipc.CodeConflict {
			t.Errorf("code = %q, want conflict", code)
		}
	}
}

func TestDeleteINBOXRefused(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.Client.Call(ipc.MethodFoldersDelete, ipc.FoldersDeleteParams{Name: "Inbox", Confirmed: true}, nil)
	if err == nil {
		t.Fatal("deleting INBOX should be refused even with confirmed=true")
	}
	if code := callErr(t, err).Code; code != ipc.CodeConflict {
		t.Errorf("code = %q, want conflict", code)
	}
}

func TestDeleteNonEmptyRequiresConfirmation(t *testing.T) {
	f := newFixture(t, nil)

	if err := f.Mail.AppendRaw("Trash", strings.Join([]string{
		"From: someone@example.test",
		"To: " + f.Mail.User,
		"Subject: keep me",
		"Date: Mon, 02 Jan 2006 15:04:05 -0700",
		"",
		"body",
	}, "\r\n")); err != nil {
		t.Fatalf("append to Trash: %v", err)
	}

	// Dry run must show the destructive command and how much mail is at risk.
	var dry ipc.FolderMutationData
	if _, err := f.Client.Call(ipc.MethodFoldersDelete, ipc.FoldersDeleteParams{
		Name: "Trash", DryRun: true,
	}, &dry); err != nil {
		t.Fatalf("delete dry run: %v", err)
	}
	if !strings.Contains(strings.Join(dry.Plan, "\n"), `DELETE "Trash"`) {
		t.Errorf("plan = %v, want a DELETE line", dry.Plan)
	}

	// Without confirmation: refused, and the mailbox must survive.
	_, err := f.Client.Call(ipc.MethodFoldersDelete, ipc.FoldersDeleteParams{Name: "Trash"}, nil)
	if err == nil {
		t.Fatal("deleting a non-empty mailbox without confirmation should be refused")
	}
	remote := callErr(t, err)
	if remote.Code != ipc.CodeConflict {
		t.Errorf("code = %q, want conflict", remote.Code)
	}
	if !strings.Contains(remote.Hint, "--yes") {
		t.Errorf("hint = %q, should tell the operator about --yes", remote.Hint)
	}

	// With confirmation it goes through.
	if _, err := f.Client.Call(ipc.MethodFoldersDelete, ipc.FoldersDeleteParams{Name: "Trash", Confirmed: true}, nil); err != nil {
		t.Fatalf("confirmed delete: %v", err)
	}
	var list ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &list); err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	for _, folder := range list.Folders {
		if folder.Name == "Trash" {
			t.Fatal("Trash still listed after a confirmed delete")
		}
	}
}

func TestRenameReportsUIDValidityComparison(t *testing.T) {
	f := newFixture(t, nil)

	var dry ipc.FolderMutationData
	if _, err := f.Client.Call(ipc.MethodFoldersRename, ipc.FoldersRenameParams{
		From: "Drafts", To: "Outbox", DryRun: true,
	}, &dry); err != nil {
		t.Fatalf("rename dry run: %v", err)
	}
	if dry.UIDValidityBefore == 0 || !dry.DryRun {
		t.Errorf("dry run = %+v, want the source UIDVALIDITY and dry_run", dry)
	}
	var list ipc.FoldersListData
	if _, err := f.Client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &list); err != nil {
		t.Fatalf("list after dry run: %v", err)
	}
	for _, folder := range list.Folders {
		if folder.Name == "Outbox" {
			t.Fatal("dry run renamed the mailbox")
		}
	}

	var done ipc.FolderMutationData
	if _, err := f.Client.Call(ipc.MethodFoldersRename, ipc.FoldersRenameParams{
		From: "Drafts", To: "Outbox",
	}, &done); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if done.UIDValidityAfter == 0 {
		t.Error("rename should re-LIST and report the destination UIDVALIDITY")
	}
	// The comparison decides cache invalidation; the flag must be consistent
	// with the two values it reports.
	wantInvalidated := done.UIDValidityBefore == 0 || done.UIDValidityAfter == 0 ||
		done.UIDValidityBefore != done.UIDValidityAfter
	if done.CacheInvalidated != wantInvalidated {
		t.Errorf("cache_invalidated = %v, want %v (before=%d after=%d)",
			done.CacheInvalidated, wantInvalidated, done.UIDValidityBefore, done.UIDValidityAfter)
	}
}
