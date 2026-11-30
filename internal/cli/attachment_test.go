package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestRunAttachmentUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunAttachment(nil, &stdout, &stderr); code != 2 {
		t.Errorf("no subcommand exit = %d, want 2", code)
	}
	if code := RunAttachment([]string{"bogus"}, &stdout, &stderr); code != 2 {
		t.Errorf("unknown subcommand exit = %d, want 2", code)
	}
	if code := RunAttachment([]string{"help"}, &stdout, &stderr); code != 0 {
		t.Errorf("help exit = %d, want 0", code)
	}
	if code := RunAttachmentDownload([]string{"--uid", "3"}, &stdout, &stderr); code != 2 {
		t.Errorf("missing part exit = %d, want 2", code)
	}
	stderr.Reset()
	if code := RunAttachmentDownload([]string{"--part", "1"}, &stdout, &stderr); code != 2 {
		t.Errorf("missing uid exit = %d, want 2", code)
	}
}

func TestRunAttachmentNeedsDaemon(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	msg := captureCLIStderr(t, func() {
		if code := RunAttachmentDownload([]string{
			"--uid", "1", "--part", "1", "--dest", t.TempDir(), "--yes",
		}, &bytes.Buffer{}, os.Stderr); code != 1 {
			t.Errorf("exit = %d, want 1", code)
		}
	})
	if !strings.Contains(msg, "dmail daemon") {
		t.Errorf("error should point at the daemon: %q", msg)
	}
}
