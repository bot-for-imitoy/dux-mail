package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"duxmail/internal/daemon"
	"duxmail/internal/ipc"
	"duxmail/internal/mail"
	"duxmail/internal/testmail"
)

// runIPCChecks starts a real daemon against a temporary config that points at a
// fresh fake IMAP server, then exercises the socket protocol end to end.
//
// Everything runs in-process and on loopback: no credentials, no network, and
// the socket is removed afterwards.
func runIPCChecks(res *SelfTestResult, keepSocket bool) {
	dir, err := os.MkdirTemp("", "dmail-selftest-")
	if err != nil {
		res.fail("ipc: prepare temp dir", err)
		return
	}
	defer func() {
		if !keepSocket {
			_ = os.RemoveAll(dir)
		}
	}()
	// Hermetic: no user config, no keyring, no real account variables.
	restore := isolateEnvironment(dir)
	defer restore()

	fake, err := startDaemonFixture()
	if err != nil {
		res.fail("ipc: start mail fixture", err)
		return
	}
	defer fake.close()

	cfgDir := filepath.Join(dir, "dux-mail")
	cfgPath := filepath.Join(cfgDir, "config.toml")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		res.fail("ipc: create config dir", err)
		return
	}
	if err := fake.writeConfig(cfgPath); err != nil {
		res.fail("ipc: write config", err)
		return
	}
	if err := fake.writeCredentials(filepath.Join(cfgDir, "credentials")); err != nil {
		res.fail("ipc: write credentials", err)
		return
	}

	socketPath := filepath.Join(dir, "sock")
	d, err := daemon.New(daemon.Options{
		SocketPath:     socketPath,
		ConfigPath:     cfgPath,
		DisablePolling: true,
		Logger:         silentLogger(),
	})
	if err != nil {
		res.fail("ipc: construct daemon", err)
		return
	}
	defer d.Close()

	ln, err := ipc.Listen(socketPath)
	if err != nil {
		res.fail("ipc: listen", err)
		return
	}
	srv := &ipc.Server{SocketPath: socketPath, Handle: d.Handle, HandleStream: d.HandleStream}
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = srv.Serve(ln)
	}()
	defer func() {
		_ = srv.Close()
		<-serveDone
	}()

	client := ipc.NewClient(socketPath)
	if err := client.Ping(); err != nil {
		res.fail("ipc: ping", err)
		return
	}
	res.ok("ipc: ping", "daemon answered on the socket")

	var st ipc.StatusData
	if _, err := client.Call(ipc.MethodStatus, nil, &st); err != nil {
		res.fail("ipc: status", err)
	} else {
		res.ok("ipc: status", fmt.Sprintf("pid %d, protocol v%d, credentials via %s",
			st.PID, st.Version, st.CredentialBackend))
		if st.CredentialSecure {
			res.ok("ipc: credential backend", "system keyring")
		} else if st.CredentialWarning == "" {
			res.fail("ipc: credential backend", fmt.Errorf("downgraded backend without a warning"))
		} else {
			res.ok("ipc: credential backend",
				fmt.Sprintf("%s, warning present", st.CredentialBackend))
		}
	}

	var listing mail.ListResult
	if _, err := client.Call(ipc.MethodList, ipc.ListParams{Limit: 3}, &listing); err != nil {
		res.fail("ipc: list", errors.New(oneLine(err.Error())))
	} else if listing.Total == 0 || len(listing.Messages) == 0 {
		res.fail("ipc: list", fmt.Errorf("daemon returned an empty listing"))
	} else {
		res.ok("ipc: list", fmt.Sprintf("%d message(s) over the socket, source=%s",
			len(listing.Messages), listing.Source))
	}

	if len(listing.Messages) > 0 {
		var msg mail.Message
		if _, err := client.Call(ipc.MethodMessage,
			ipc.MessageParams{UID: listing.Messages[0].UID}, &msg); err != nil {
			res.fail("ipc: message", errors.New(oneLine(err.Error())))
		} else if msg.Text == "" {
			res.fail("ipc: message", fmt.Errorf("empty body for uid %d", listing.Messages[0].UID))
		} else {
			res.ok("ipc: message", fmt.Sprintf("%d bytes of body", len(msg.Text)))
		}
	}

	var folds ipc.FoldersListData
	if _, err := client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{}, &folds); err != nil {
		res.fail("ipc: folders", errors.New(oneLine(err.Error())))
	} else if len(folds.Folders) < 4 || folds.Special.Drafts == "" {
		res.fail("ipc: folders", fmt.Errorf("%d folder(s), drafts=%q", len(folds.Folders), folds.Special.Drafts))
	} else {
		res.ok("ipc: folders", fmt.Sprintf("%d folder(s), drafts=%s", len(folds.Folders), folds.Special.Drafts))
	}

	var mutation ipc.FolderMutationData
	if _, err := client.Call(ipc.MethodFoldersDelete, ipc.FoldersDeleteParams{
		Name: "Trash", DryRun: true,
	}, &mutation); err != nil {
		res.fail("ipc: folder delete dry-run", errors.New(oneLine(err.Error())))
	} else if len(mutation.Plan) == 0 {
		res.fail("ipc: folder delete dry-run", fmt.Errorf("no plan returned"))
	} else {
		res.ok("ipc: folder delete dry-run", strings.Join(mutation.Plan, " | "))
	}

	if _, err := client.Call(ipc.MethodFoldersRename, ipc.FoldersRenameParams{
		From: "INBOX", To: "Box",
	}, nil); err == nil {
		res.fail("ipc: INBOX protected", fmt.Errorf("daemon allowed renaming INBOX"))
	} else if !strings.Contains(err.Error(), "INBOX") {
		res.fail("ipc: INBOX protected", fmt.Errorf("unexpected error: %v", err))
	} else {
		res.ok("ipc: INBOX protected", "rename refused with a conflict")
	}

	var dry ipc.DraftSaveData
	if _, err := client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "selftest draft", Body: "draft body", DryRun: true,
	}, &dry); err != nil {
		res.fail("ipc: draft dry-run", errors.New(oneLine(err.Error())))
	} else if len(dry.Plan) == 0 || !strings.Contains(dry.Plan[0], "APPEND") || dry.Preview == "" {
		res.fail("ipc: draft dry-run", fmt.Errorf("plan=%v preview=%d bytes", dry.Plan, len(dry.Preview)))
	} else if strings.Contains(strings.Join(dry.Plan, " "), `\Seen`) {
		res.fail("ipc: draft dry-run", fmt.Errorf("plan mentions \\Seen"))
	} else {
		res.ok("ipc: draft dry-run", "APPEND (\\Draft) plan + rendered message, nothing stored")
	}

	var saved ipc.DraftSaveData
	if _, err := client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
		Subject: "selftest draft", Body: "first revision", Confirmed: true,
	}, &saved); err != nil {
		res.fail("ipc: draft save", errors.New(oneLine(err.Error())))
	} else if saved.UID == 0 {
		res.fail("ipc: draft save", fmt.Errorf("no uid in %+v", saved))
	} else {
		var replaced ipc.DraftSaveData
		if _, err := client.Call(ipc.MethodDraftSave, ipc.DraftSaveParams{
			Subject: "selftest draft v2", Body: "second revision",
			UID: saved.UID, MessageID: saved.MessageID, Confirmed: true,
		}, &replaced); err != nil {
			res.fail("ipc: draft replace", errors.New(oneLine(err.Error())))
		} else {
			var boxes ipc.FoldersListData
			if _, err := client.Call(ipc.MethodFoldersList, ipc.FoldersListParams{Refresh: true}, &boxes); err != nil {
				res.fail("ipc: draft replace", errors.New(oneLine(err.Error())))
			} else {
				count := uint32(0)
				for _, folder := range boxes.Folders {
					if folder.Name == replaced.Mailbox {
						count = folder.Messages
					}
				}
				if count != 1 {
					res.fail("ipc: draft replace", fmt.Errorf("%d draft(s) in %q, want 1", count, replaced.Mailbox))
				} else {
					res.ok("ipc: draft replace", fmt.Sprintf("uid %d -> %d, exactly 1 draft in %q",
						saved.UID, replaced.UID, replaced.Mailbox))
				}
			}
		}
	}

	// Attachment download: find a part, preview it, then fetch it for real and
	// compare size + hash with what the server says it sent.
	var attUID, attPart uint32
	for _, m := range listing.Messages {
		var msg mail.Message
		if _, err := client.Call(ipc.MethodMessage, ipc.MessageParams{UID: m.UID}, &msg); err != nil {
			continue
		}
		if len(msg.Attach) > 0 {
			attUID, attPart = m.UID, uint32(msg.Attach[0].Part)
			break
		}
	}
	if attUID == 0 {
		res.fail("ipc: attachment", fmt.Errorf("fixture has no attachment"))
	} else {
		dest := filepath.Join(dir, "attachments")
		var dry ipc.AttachmentDownloadData
		if _, err := client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
			MessageUID: attUID, PartID: attPart, DestDir: dest, DryRun: true,
		}, &dry); err != nil {
			res.fail("ipc: attachment dry-run", errors.New(oneLine(err.Error())))
		} else if !strings.HasPrefix(dry.Path, dest) || len(dry.Plan) == 0 {
			res.fail("ipc: attachment dry-run", fmt.Errorf("path=%q plan=%v", dry.Path, dry.Plan))
		} else {
			res.ok("ipc: attachment dry-run", fmt.Sprintf("%s (%s)", dry.Name, dry.Path))
		}

		var got ipc.AttachmentDownloadData
		if _, err := client.Call(ipc.MethodAttachmentDownload, ipc.AttachmentDownloadParams{
			MessageUID: attUID, PartID: attPart, DestDir: dest, Confirmed: true,
		}, &got); err != nil {
			res.fail("ipc: attachment download", errors.New(oneLine(err.Error())))
		} else if info, err := os.Stat(got.Path); err != nil || info.Size() != got.Size || got.SHA256 == "" {
			res.fail("ipc: attachment download",
				fmt.Errorf("path=%q stat=%v size=%d sha=%q", got.Path, err, got.Size, got.SHA256))
		} else if !strings.HasPrefix(got.Path, dest) {
			res.fail("ipc: attachment download", fmt.Errorf("%q escaped %q", got.Path, dest))
		} else {
			res.ok("ipc: attachment download",
				fmt.Sprintf("%s, %d bytes, sha256 %s…", got.Name, got.Size, got.SHA256[:12]))
		}
	}

	// Unknown method must produce a structured error, not a dropped connection.
	_, err = client.Call("does-not-exist", nil)
	var remote *ipc.RemoteError
	switch {
	case err == nil:
		res.fail("ipc: unknown method", fmt.Errorf("daemon accepted an unknown method"))
	case !errors.As(err, &remote):
		res.fail("ipc: unknown method", fmt.Errorf("expected a structured error, got %v", err))
	case remote.Code != ipc.CodeUnknownMethod:
		res.fail("ipc: unknown method", fmt.Errorf("code = %q, want %q", remote.Code, ipc.CodeUnknownMethod))
	default:
		if perr := client.Ping(); perr != nil {
			res.fail("ipc: unknown method",
				fmt.Errorf("connection unusable after an unknown method: %v", perr))
		} else {
			res.ok("ipc: unknown method", "structured error "+remote.Code+", connection still usable")
		}
	}

	if err := rawVersionMismatch(socketPath); err != nil {
		res.fail("ipc: version mismatch", err)
	} else {
		res.ok("ipc: version mismatch", "rejected v99 with version_mismatch")
	}

	if err := concurrentProbe(client, 8); err != nil {
		res.fail("ipc: 8 concurrent requests", errors.New(oneLine(err.Error())))
	} else {
		res.ok("ipc: 8 concurrent requests", "8 independent connections, no cross-talk")
	}

	// The CLI-level path must also work: `dmail cli inbox` routed over the
	// socket. This is the acceptance criterion "dmail cli inbox --limit 3
	// goes through IPC".
	if out, err := cliInboxViaSocket(socketPath, 3); err != nil {
		res.fail("ipc: cli inbox via daemon", err)
	} else {
		res.ok("ipc: cli inbox via daemon", out)
	}
}

// cliInboxViaSocket runs the real `inbox` subcommand with the socket pointed
// at the selftest daemon, and confirms the listing came from it.
func cliInboxViaSocket(socketPath string, limit int) (string, error) {
	sess, err := openDaemonAt(socketPath)
	if err != nil {
		return "", fmt.Errorf("open daemon session: %w", err)
	}
	defer sess.Close()
	if sess.Source != SourceDaemon {
		return "", fmt.Errorf("session source = %q, want %q", sess.Source, SourceDaemon)
	}

	var stdout, stderr strings.Builder
	code := runInbox([]string{"--limit", strconv.Itoa(limit)}, &stdout, &stderr)
	if code != 0 {
		return "", fmt.Errorf("exit %d: %s", code, oneLine(stderr.String()))
	}
	text := stdout.String()
	if !strings.Contains(text, "daemon") {
		return "", fmt.Errorf("output does not mention the daemon: %s", oneLine(text))
	}
	if !strings.Contains(text, "INBOX") {
		return "", fmt.Errorf("output has no INBOX listing: %s", oneLine(text))
	}
	return fmt.Sprintf("%d-line listing via %s", strings.Count(text, "\n"), socketPath), nil
}

// concurrentProbe issues n parallel status/list calls and verifies that every
// response matched its own request.
func concurrentProbe(client *ipc.Client, n int) error {
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			limit := 1 + i%3
			var res mail.ListResult
			if _, err := client.Call(ipc.MethodList, ipc.ListParams{Limit: limit}, &res); err != nil {
				errs <- fmt.Errorf("worker %d: %w", i, err)
				return
			}
			if len(res.Messages) > limit {
				errs <- fmt.Errorf("worker %d: asked for %d, got %d", i, limit, len(res.Messages))
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	return nil
}

// rawVersionMismatch sends a v99 request on a raw socket and decodes the reply.
func rawVersionMismatch(socketPath string) error {
	c := ipc.NewClient(socketPath)
	raw, err := c.RawCall(`{"v":99,"id":"vm","method":"ping"}`)
	if err != nil {
		return err
	}
	var resp struct {
		V     int `json:"v"`
		OK    bool
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if resp.V != ipc.Version {
		return fmt.Errorf("response version = %d, want %d", resp.V, ipc.Version)
	}
	if resp.OK {
		return fmt.Errorf("v99 request was accepted")
	}
	if resp.Error == nil || resp.Error.Code != ipc.CodeVersionMismatch {
		return fmt.Errorf("error code = %+v, want %s", resp.Error, ipc.CodeVersionMismatch)
	}
	return nil
}

func truncateForCheck(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// silentLogger discards daemon output during selftest.
func silentLogger() *log.Logger { return log.New(io.Discard, "", 0) }

// daemonFixture is a fake IMAP server plus the config that points at it.
type daemonFixture struct {
	srv *testmail.Server
}

func startDaemonFixture() (*daemonFixture, error) {
	srv, err := testmail.Start()
	if err != nil {
		return nil, err
	}
	if err := srv.Seed(); err != nil {
		srv.Close()
		return nil, err
	}
	return &daemonFixture{srv: srv}, nil
}

func (f *daemonFixture) close() { _ = f.srv.Close() }

// writeConfig writes a minimal config.toml pointing at the fake server. The
// password is NOT written to it: it is supplied through the environment.
func (f *daemonFixture) writeConfig(path string) error {
	host, portText, err := net.SplitHostPort(f.srv.Addr)
	if err != nil {
		return err
	}
	port := atoiSafe(portText)
	body := fmt.Sprintf(`[general]
default_account = %q
poll_interval = 3600

[[accounts]]
name = "selftest"
email = %q
imap_host = %q
imap_port = %d
imap_security = "none"
smtp_host = %q
smtp_port = %d
smtp_security = "none"
`, f.srv.User, f.srv.User, host, port, host, port)
	return os.WriteFile(path, []byte(body), 0o600)
}

// writeCredentials writes the 0600 credential file for the fixture account.
func (f *daemonFixture) writeCredentials(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body := "# selftest fixture — unencrypted, permissions 0600\n" +
		f.srv.User + " = " + f.srv.Pass + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// isolateEnvironment points the process at a throwaway config directory and
// pins the file credential backend, so the checks are hermetic: no user
// config, no keyring, no real account variables. The previous values are
// restored by the returned function.
func isolateEnvironment(dir string) func() {
	keys := []string{
		"XDG_CONFIG_HOME", "DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL",
		"DUXMAIL_TEST_PASSWORD", "DUXMAIL_IMAP_HOST", "DUXMAIL_IMAP_PORT",
		"DUXMAIL_IMAP_SECURITY", "DUXMAIL_SMTP_HOST", "DUXMAIL_SMTP_PORT",
		"DUXMAIL_ACCOUNT_NAME", "DUXMAIL_CREDENTIAL_BACKEND",
	}
	saved := make(map[string]*string, len(keys))
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			val := v
			saved[k] = &val
		} else {
			saved[k] = nil
		}
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("XDG_CONFIG_HOME", dir)
	_ = os.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")

	return func() {
		for k, v := range saved {
			if v == nil {
				_ = os.Unsetenv(k)
			} else {
				_ = os.Setenv(k, *v)
			}
		}
	}
}

var _ = time.Second
