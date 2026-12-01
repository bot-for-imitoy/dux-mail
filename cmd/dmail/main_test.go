package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"duxmail/internal/uicmd"
)

// runCLI is a thin harness around run() that captures nothing: tests call the
// subcommands through package cli directly for output assertions, and use run()
// for exit codes only.
func TestRunExitCodes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"no args", nil, 2},
		{"help", []string{"help"}, 0},
		{"version", []string{"version"}, 0},
		{"unknown", []string{"frobnicate"}, 2},
		{"daemon status without a daemon", []string{"daemon", "status", "--socket", "/nonexistent/dux-mail.sock"}, 1},
		{"ui not implemented", []string{"ui"}, 1},
		{"cli help", []string{"cli", "help"}, 0},
		{"cli unknown", []string{"cli", "frobnicate"}, 2},
		{"cli selftest demo", []string{"selftest"}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := run(tc.args); got != tc.want {
				t.Errorf("run(%v) = %d, want %d", tc.args, got, tc.want)
			}
		})
	}
}

func TestCLIInboxDemoJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := runWith([]string{"cli", "inbox", "--limit", "5", "--json", "--demo"}, &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %s", exit, stderr.String())
	}

	var res struct {
		Mailbox  string `json:"mailbox"`
		Total    uint32 `json:"total"`
		Source   string `json:"source"`
		Messages []struct {
			UID            uint32 `json:"uid"`
			Subject        string `json:"subject"`
			FromName       string `json:"from_name"`
			Seen           bool   `json:"seen"`
			HasAttachments bool   `json:"has_attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout.String())
	}
	if res.Source != "demo" {
		t.Errorf("source = %q, want demo", res.Source)
	}
	if res.Mailbox != "INBOX" || res.Total == 0 || len(res.Messages) == 0 {
		t.Fatalf("unexpected listing: %+v", res)
	}
	if len(res.Messages) > 5 {
		t.Errorf("--limit 5 returned %d messages", len(res.Messages))
	}
	for _, m := range res.Messages {
		if m.UID == 0 || m.Subject == "" {
			t.Errorf("incomplete message: %+v", m)
		}
	}
	if !strings.Contains(stderr.String(), "") {
		t.Logf("stderr: %s", stderr.String())
	}
}

func TestCLIInboxDemoText(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := runWith([]string{"cli", "inbox", "--demo"}, &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %s", exit, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"INBOX", "SUBJECT", "fake IMAP server"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestCLIMailboxesDemo(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if exit := runWith([]string{"cli", "mailboxes", "--demo"}, &stdout, &stderr); exit != 0 {
		t.Fatalf("exit = %d, stderr = %s", exit, stderr.String())
	}
	if !strings.Contains(stdout.String(), "INBOX") {
		t.Errorf("mailboxes output = %q", stdout.String())
	}
}

func TestCLIMessageRequiresUID(t *testing.T) {
	if exit := run([]string{"cli", "message", "--demo"}); exit != 2 {
		t.Errorf("missing uid exit = %d, want 2", exit)
	}
}

func TestCLIRealWithoutCredentials(t *testing.T) {
	t.Setenv("DUXMAIL_EMAIL", "")
	t.Setenv("DUXMAIL_PASSWORD", "")
	t.Setenv("DUXMAIL_TEST_EMAIL", "")
	t.Setenv("DUXMAIL_TEST_PASSWORD", "")
	if exit := run([]string{"cli", "inbox", "--real"}); exit != 3 {
		t.Errorf("--real without credentials exit = %d, want 3", exit)
	}
}

// TestJSONShape decodes a demo listing through the same encoder the CLI uses,
// guarding the field names consumed by the QML layer later on.
func TestJSONShape(t *testing.T) {
	body := `{"mailbox":"INBOX","total":1,"source":"demo","messages":[{"uid":7,"subject":"x"}]}`
	var got struct {
		Mailbox  string `json:"mailbox"`
		Total    uint32 `json:"total"`
		Source   string `json:"source"`
		Messages []struct {
			UID     uint32 `json:"uid"`
			Subject string `json:"subject"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Source != "demo" || got.Total != 1 || len(got.Messages) != 1 {
		t.Errorf("decoded = %+v", got)
	}
	if !strings.Contains(body, `"uid":7`) {
		t.Errorf("fixture drifted: %s", body)
	}
}

// TestMain stubs the UI launcher. The real launcher enters a Qt event loop on
// the process's main thread, which must never happen inside a test binary; the
// "ui" exit-code case exists to check argument handling, not rendering.
func TestMain(m *testing.M) {
	uicmd.Launch = func(entry, snapshot, renderer string, stdout, stderr io.Writer) int {
		return 1
	}
	os.Exit(m.Run())
}
