package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestFoldersDemoListing(t *testing.T) {
	sess, err := OpenDemo()
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer sess.Close()

	list, err := sess.Folders(false)
	if err != nil {
		t.Fatalf("folders: %v", err)
	}
	if list.Source != string(SourceDemo) {
		t.Errorf("source = %q, want demo", list.Source)
	}
	if len(list.Folders) != 4 {
		t.Fatalf("folders = %d, want 4", len(list.Folders))
	}
	if list.Folders[0].Name != "INBOX" {
		t.Errorf("first folder = %q, want INBOX", list.Folders[0].Name)
	}
	// No RFC 6154 on the fake server: the name fallback must still find Drafts.
	if list.Special["drafts"] != "Drafts" {
		t.Errorf("special[drafts] = %q, want Drafts", list.Special["drafts"])
	}
	var drafts folderRow
	for _, f := range list.Folders {
		if f.Name == "Drafts" {
			drafts = f
		}
	}
	if drafts.SpecialUse != "drafts" || drafts.SpecialUseSource != "name" {
		t.Errorf("Drafts row = %+v, want role drafts from name", drafts)
	}
	if drafts.UIDValidity == 0 {
		t.Error("Drafts row has no UIDVALIDITY")
	}
}

func TestFolderMutationsRefuseDirectSessions(t *testing.T) {
	sess, err := OpenDemo()
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer sess.Close()

	if _, err := sess.CreateFolder("Projects", true); err == nil {
		t.Error("create should refuse a direct session")
	}
	if _, err := sess.RenameFolder("Drafts", "Outbox", true); err == nil {
		t.Error("rename should refuse a direct session")
	}
	if _, err := sess.DeleteFolder("Drafts", false, true); err == nil {
		t.Error("delete should refuse a direct session")
	}
}

func TestRunFoldersDemoOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunFolders([]string{"--demo"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"NAME", "ROLE", "UIDVALIDITY", "INBOX", "drafts -> Drafts"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRunFoldersJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunFolders([]string{"--demo", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{`"folders"`, `"uid_validity"`, `"drafts": "Drafts"`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON missing %q:\n%s", want, out)
		}
	}
}

func TestRunFolderCreateUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunFolderCreate([]string{"--demo"}, &stdout, &stderr); code != 2 {
		t.Errorf("missing NAME exit = %d, want 2", code)
	}
	if code := RunFolderRename([]string{"--demo", "only-one"}, &stdout, &stderr); code != 2 {
		t.Errorf("rename with one arg exit = %d, want 2", code)
	}
	if code := RunFolderDelete([]string{"--demo"}, &stdout, &stderr); code != 2 {
		t.Errorf("delete without NAME exit = %d, want 2", code)
	}
}
