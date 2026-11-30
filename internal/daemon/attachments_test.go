package daemon

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"duxmail/internal/attach"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
)

// attachmentFixture returns the UID and part id of the fixture's PDF.
func attachmentFixture(t *testing.T, f *fixture) (uint32, uint32) {
	t.Helper()
	cl := fixtureClient(t, f)
	res, err := cl.List(mail.ListOptions{Limit: 20})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, m := range res.Messages {
		if !m.HasAttachments {
			continue
		}
		msg, err := cl.FetchMessage("INBOX", m.UID)
		if err != nil || len(msg.Attach) == 0 {
			continue
		}
		return m.UID, uint32(msg.Attach[0].Part)
	}
	t.Fatal("fixture has no attachment")
	return 0, 0
}

func TestAttachmentDryRunPreviewsPath(t *testing.T) {
	f := newFixture(t, nil)
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	var data ipc.AttachmentDownloadData
	if _, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, DryRun: true,
	}, &data); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !data.DryRun || data.Path == "" {
		t.Fatalf("dry run = %+v, want a path", data)
	}
	if !strings.HasPrefix(data.Path, dest+string(os.PathSeparator)) {
		t.Errorf("preview path %q outside %q", data.Path, dest)
	}
	if data.Name != "report.pdf" {
		t.Errorf("name = %q, want report.pdf", data.Name)
	}
	if len(data.Plan) == 0 || !strings.Contains(strings.Join(data.Plan, "\n"), "BODY.PEEK") {
		t.Errorf("plan = %v, want a BODY.PEEK line", data.Plan)
	}
	if _, err := os.Stat(data.Path); !os.IsNotExist(err) {
		t.Errorf("dry run created %q", data.Path)
	}
	entries, _ := os.ReadDir(dest)
	if len(entries) != 0 {
		t.Errorf("dry run created %d entries in the destination", len(entries))
	}
}

func TestAttachmentDownloadNeedsConfirmation(t *testing.T) {
	f := newFixture(t, nil)
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	_, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest,
	}, nil)
	if err == nil {
		t.Fatal("an unconfirmed download should be refused")
	}
	if code := callErr(t, err).Code; code != ipc.CodeNotConfirmed {
		t.Errorf("code = %q, want %q", code, ipc.CodeNotConfirmed)
	}
	entries, _ := os.ReadDir(dest)
	if len(entries) != 0 {
		t.Errorf("refused download wrote %d entries", len(entries))
	}
}

func TestAttachmentDownloadStreamsContent(t *testing.T) {
	f := newFixture(t, nil)
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	var data ipc.AttachmentDownloadData
	events, _, err := f.Client.CallWithEvents(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
	}, []string{ipc.EventAttachmentProgress, ipc.EventAttachmentDone}, &data)
	if err != nil {
		t.Fatalf("download: %v", err)
	}

	info, err := os.Stat(data.Path)
	if err != nil {
		t.Fatalf("stat downloaded file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	if info.Size() != 19 || data.Size != 19 {
		t.Errorf("size = %d (payload %d), want 19", info.Size(), data.Size)
	}
	want := sha256.Sum256([]byte("%PDF-1.4\n%\xc3\xa4\xc3\xbc\xc3\xb6\xc3\x9f\n"))
	if data.SHA256 != hex.EncodeToString(want[:]) {
		t.Errorf("sha256 = %q, want %q", data.SHA256, hex.EncodeToString(want[:]))
	}

	// Progress must arrive, be monotonic, and finish at 100%; done must follow.
	var lastReceived int64
	sawProgress, sawDone := false, false
	for _, ev := range events {
		switch ev.Event {
		case ipc.EventAttachmentProgress:
			var p ipc.AttachmentProgressData
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				t.Fatalf("progress payload: %v", err)
			}
			if p.Received < lastReceived {
				t.Errorf("progress went backwards: %d -> %d", lastReceived, p.Received)
			}
			if p.MessageUID != uid || p.PartID != part {
				t.Errorf("progress for wrong part: %+v", p)
			}
			lastReceived = p.Received
			sawProgress = true
		case ipc.EventAttachmentDone:
			var d ipc.AttachmentDoneData
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				t.Fatalf("done payload: %v", err)
			}
			if d.Path != data.Path || d.Size != 19 || d.SHA256 != data.SHA256 {
				t.Errorf("done payload = %+v, response = %+v", d, data)
			}
			sawDone = true
		}
	}
	if !sawProgress {
		t.Error("no attachment.progress event")
	}
	if !sawDone {
		t.Error("no attachment.done event")
	}
}

func TestAttachmentDownloadNeverOverwrites(t *testing.T) {
	f := newFixture(t, nil)
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	var first ipc.AttachmentDownloadData
	if _, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
	}, &first); err != nil {
		t.Fatalf("first download: %v", err)
	}
	if err := os.WriteFile(first.Path, []byte("user content"), 0o600); err != nil {
		t.Fatalf("overwrite marker: %v", err)
	}

	var second ipc.AttachmentDownloadData
	if _, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
	}, &second); err != nil {
		t.Fatalf("second download: %v", err)
	}
	if second.Path == first.Path {
		t.Fatalf("second download reused %q", first.Path)
	}
	kept, err := os.ReadFile(first.Path)
	if err != nil || string(kept) != "user content" {
		t.Errorf("existing file was modified: %q (%v)", kept, err)
	}
	if !second.Replaced {
		t.Error("replaced should report the suffixed name")
	}
	if _, err := os.Stat(second.Path); err != nil {
		t.Errorf("second file missing: %v", err)
	}
}

func TestAttachmentDownloadRefusesSymlinkTarget(t *testing.T) {
	f := newFixture(t, nil)
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	var first ipc.AttachmentDownloadData
	if _, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, DryRun: true,
	}, &first); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(first.Path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatalf("victim: %v", err)
	}
	if err := os.Symlink(victim, first.Path); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	var second ipc.AttachmentDownloadData
	if _, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
	}, &second); err != nil {
		t.Fatalf("download onto symlink: %v", err)
	}
	if second.Path == first.Path {
		t.Error("download replaced the symlink entry")
	}
	kept, err := os.ReadFile(victim)
	if err != nil || string(kept) != "keep me" {
		t.Fatalf("symlink target was written: %q (%v)", kept, err)
	}
	if !strings.HasSuffix(second.Name, "-1.pdf") {
		t.Errorf("name = %q, want a -1 suffix", second.Name)
	}
}

func TestAttachmentDownloadEnforcesLimitAndCleansUp(t *testing.T) {
	f := newFixture(t, nil)
	f.Daemon.maxAttachment = 5
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	_, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
		MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
	}, nil)
	if err == nil {
		t.Fatal("a 19-byte attachment should exceed a 5-byte limit")
	}
	if code := callErr(t, err).Code; code != ipc.CodeTooLarge {
		t.Errorf("code = %q, want %q", code, ipc.CodeTooLarge)
	}
	var left []string
	_ = filepath.Walk(dest, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			left = append(left, path)
		}
		return nil
	})
	if len(left) != 0 {
		t.Errorf("aborted download left %v", left)
	}
}

func TestAttachmentDownloadParallel(t *testing.T) {
	f := newFixture(t, nil)
	uid, part := attachmentFixture(t, f)
	dest := t.TempDir()

	const workers = 4
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		paths []string
		errs  []error
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var data ipc.AttachmentDownloadData
			_, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
				MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
			}, &data)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			paths = append(paths, data.Path)
		}()
	}
	wg.Wait()
	if len(errs) != 0 {
		t.Fatalf("parallel downloads failed: %v", errs)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			t.Errorf("two downloads published %q", p)
		}
		seen[p] = true
		if info, err := os.Stat(p); err != nil || info.Size() != 19 {
			t.Errorf("file %q: %v size=%v", p, err, info)
		}
	}
}

// appendAttachmentMessage appends a one-attachment message with the given
// remote file name and returns its uid and part number, resolved through IMAP
// (so the test exercises the same metadata path the daemon uses).
func appendAttachmentMessage(t *testing.T, f *fixture, filename string, payload []byte, id string) (uint32, uint32) {
	t.Helper()
	encoded := base64.StdEncoding.EncodeToString(payload)
	raw := strings.Join([]string{
		"From: sender@example.test",
		"To: " + f.Mail.User,
		"Subject: attachment " + id,
		"Date: Mon, 02 Jan 2006 15:04:05 -0700",
		"Message-ID: <" + id + "@example.test>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="b"`,
		"",
		"--b",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"see attachment",
		"--b",
		"Content-Type: application/octet-stream",
		`Content-Disposition: attachment; filename="` + filename + `"`,
		"Content-Transfer-Encoding: base64",
		"",
		encoded,
		"--b--",
		"",
	}, "\r\n")
	if err := f.Mail.AppendRaw("INBOX", raw); err != nil {
		t.Fatalf("append message with filename %q: %v", filename, err)
	}
	cl := fixtureClient(t, f)
	uids, err := cl.FindByMessageID("INBOX", "<"+id+"@example.test>")
	if err != nil || len(uids) != 1 {
		t.Fatalf("find appended message %q: %v (%v)", id, err, uids)
	}
	msg, err := cl.FetchMessage("INBOX", uids[0])
	if err != nil || len(msg.Attach) == 0 {
		t.Fatalf("parse appended message %q: %v", id, err)
	}
	return uids[0], uint32(msg.Attach[0].Part)
}

// TestAttachmentHostileNamesTable is the required table: every one of these
// remote names must end up inside the destination and must not overwrite the
// file it collides with.
func TestAttachmentHostileNamesTable(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{name: "parent traversal", raw: "../../x"},
		{name: "absolute path", raw: "/etc/passwd"},
		{name: "nested traversal", raw: "a/../../b"},
		{name: "bare dots", raw: ".."},
		{name: "255 bytes", raw: strings.Repeat("L", 255) + ".txt"},
		{name: "CJK", raw: "报告：最终版.pdf"},
		{name: "emoji", raw: "😀 报表.bin"},
		{name: "control char", raw: "a\x00b\x07c.txt"},
	}
	payload := []byte("PAYLOAD")

	for i, c := range cases {
		t.Run(c.raw, func(t *testing.T) {
			f := newFixture(t, nil)
			id := fmt.Sprintf("hostile-%d", i)
			uid, part := appendAttachmentMessage(t, f, c.raw, payload, id)
			dest := t.TempDir()

			// Seed the name the sanitiser will choose, so "does not overwrite"
			// is tested for every case rather than only the collision test.
			safe := attach.SanitizeName(c.raw, int(part))
			dir, err := attach.Dir(dest, "<"+id+"@example.test>")
			if err != nil {
				t.Fatalf("Dir: %v", err)
			}
			seeded := filepath.Join(dir, safe)
			if err := os.WriteFile(seeded, []byte("marker"), 0o600); err != nil {
				t.Fatalf("seed %q: %v", seeded, err)
			}

			var data ipc.AttachmentDownloadData
			if _, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
				MessageUID: uid, PartID: part, DestDir: dest, Confirmed: true,
			}, &data); err != nil {
				t.Fatalf("download: %v", err)
			}

			if !strings.HasPrefix(data.Path, dest+string(os.PathSeparator)) {
				t.Errorf("downloaded %q outside %q", data.Path, dest)
			}
			if data.Path == seeded {
				t.Errorf("download reused the seeded path %q", seeded)
			}
			kept, err := os.ReadFile(seeded)
			if err != nil || string(kept) != "marker" {
				t.Errorf("seeded file was overwritten: %q (%v)", kept, err)
			}
			got, err := os.ReadFile(data.Path)
			if err != nil || string(got) != string(payload) {
				t.Errorf("downloaded content = %q (%v), want %q", got, err, payload)
			}
			if strings.ContainsAny(filepath.Base(data.Path), `/\`) {
				t.Errorf("file name %q still has a separator", filepath.Base(data.Path))
			}
			if len(filepath.Base(data.Path)) > attach.MaxNameBytes {
				t.Errorf("file name %q exceeds %d bytes", filepath.Base(data.Path), attach.MaxNameBytes)
			}
		})
	}
}

// TestAttachmentMultiplePartsParallel downloads two attachments of one message
// at the same time; each must land as its own complete file.
func TestAttachmentMultiplePartsParallel(t *testing.T) {
	f := newFixture(t, nil)

	raw := strings.Join([]string{
		"From: sender@example.test",
		"To: " + f.Mail.User,
		"Subject: two attachments",
		"Date: Mon, 02 Jan 2006 15:04:05 -0700",
		"Message-ID: <two-parts@example.test>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="b"`,
		"",
		"--b",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"two files",
		"--b",
		"Content-Type: application/octet-stream",
		`Content-Disposition: attachment; filename="first.bin"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("FIRST")),
		"--b",
		"Content-Type: application/octet-stream",
		`Content-Disposition: attachment; filename="second.bin"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("SECOND")),
		"--b--",
		"",
	}, "\r\n")
	if err := f.Mail.AppendRaw("INBOX", raw); err != nil {
		t.Fatalf("append: %v", err)
	}
	cl := fixtureClient(t, f)
	uids, err := cl.FindByMessageID("INBOX", "<two-parts@example.test>")
	if err != nil || len(uids) != 1 {
		t.Fatalf("find: %v %v", err, uids)
	}
	msg, err := cl.FetchMessage("INBOX", uids[0])
	if err != nil || len(msg.Attach) != 2 {
		t.Fatalf("attachments = %d (%v), want 2", len(msg.Attach), err)
	}
	dest := t.TempDir()

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		paths []string
		errs  []error
	)
	for _, a := range msg.Attach {
		wg.Add(1)
		go func(part int) {
			defer wg.Done()
			var data ipc.AttachmentDownloadData
			_, err := f.Client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
				MessageUID: uids[0], PartID: uint32(part), DestDir: dest, Confirmed: true,
			}, &data)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			paths = append(paths, data.Path)
		}(a.Part)
	}
	wg.Wait()
	if len(errs) != 0 {
		t.Fatalf("parallel part downloads: %v", errs)
	}
	if len(paths) != 2 || paths[0] == paths[1] {
		t.Fatalf("paths = %v, want two distinct files", paths)
	}
	contents := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %q: %v", p, err)
		}
		contents[filepath.Base(p)] = string(b)
	}
	if contents["first.bin"] != "FIRST" || contents["second.bin"] != "SECOND" {
		t.Errorf("contents = %v", contents)
	}
}
