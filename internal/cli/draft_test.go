package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestRunDraftUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunDraft(nil, &stdout, &stderr); code != 2 {
		t.Errorf("no subcommand exit = %d, want 2", code)
	}
	if code := RunDraft([]string{"bogus"}, &stdout, &stderr); code != 2 {
		t.Errorf("unknown subcommand exit = %d, want 2", code)
	}
	if code := RunDraft([]string{"help"}, &stdout, &stderr); code != 0 {
		t.Errorf("help exit = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "dmail draft save") {
		t.Errorf("help output = %q", stdout.String())
	}
}

func TestRunDraftSaveNeedsContent(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunDraftSave([]string{"--to", "a@example.test"}, &stdout, &stderr); code != 2 {
		t.Errorf("empty draft exit = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "needs a subject or a body") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestRunDraftSaveNeedsDaemon(t *testing.T) {
	// No daemon in this environment: the command must fail with a hint, never
	// open SMTP or write a draft locally.
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	msg := captureCLIStderr(t, func() {
		var stdout bytes.Buffer
		if code := RunDraftSave([]string{
			"--subject", "x", "--body", "y", "--yes",
		}, &stdout, os.Stderr); code != 1 {
			t.Errorf("exit = %d, want 1", code)
		}
	})
	if !strings.Contains(msg, "dmail daemon") {
		t.Errorf("error should point at the daemon: %q", msg)
	}
}

// captureCLIStderr redirects the process stderr, because cli.Fail writes there.
func captureCLIStderr(t *testing.T, fn func()) string {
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
		t.Fatalf("close: %v", err)
	}
	var b bytes.Buffer
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			b.Write(buf[:n])
		}
		if err != nil {
			break
		}
	}
	return b.String()
}

func TestSplitAddrs(t *testing.T) {
	got := splitAddrs(" a@x , b@y ,, c@z ")
	if len(got) != 3 || got[0] != "a@x" || got[2] != "c@z" {
		t.Errorf("splitAddrs = %v", got)
	}
	if splitAddrs("   ") != nil {
		t.Errorf("blank input should yield nil")
	}
}
