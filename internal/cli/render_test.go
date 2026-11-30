package cli

import (
	"bytes"
	"flag"
	"io"
	"strings"
	"testing"
)

func TestDisplayWidth(t *testing.T) {
	cases := map[string]int{
		"abc":    3,
		"":       0,
		"测试":     4, // two wide runes
		"a测b":    4,
		"ｆｕｌｌ":   8, // fullwidth latin
		"emoji😀": 7, // 5 + 2
	}
	for s, want := range cases {
		if got := DisplayWidth(s); got != want {
			t.Errorf("DisplayWidth(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("hello world", 5); got != "hell…" {
		t.Errorf("Truncate ascii = %q", got)
	}
	// Wide runes must not be split; 4 cells fits exactly two CJK chars minus
	// the ellipsis cell.
	if got := Truncate("测试邮件", 5); got != "测试…" {
		t.Errorf("Truncate cjk = %q", got)
	}
	if got := Truncate("short", 10); got != "short" {
		t.Errorf("Truncate no-op = %q", got)
	}
	// Newlines are flattened so table rows never break.
	if got := Truncate("a\nb", 10); strings.Contains(got, "\n") {
		t.Errorf("Truncate kept a newline: %q", got)
	}
}

func TestPadRightAlignsCJK(t *testing.T) {
	// "测试" occupies 4 cells, so 6 cells of padding plus 2 spaces.
	got := PadRight("测试", 6)
	if DisplayWidth(got) != 6 {
		t.Errorf("PadRight width = %d, want 6 (%q)", DisplayWidth(got), got)
	}
	over := PadRight("测试测试测试", 4)
	if DisplayWidth(over) > 4 {
		t.Errorf("PadRight overflowed: %q (%d cells)", over, DisplayWidth(over))
	}
}

func TestPrintInboxRendersTable(t *testing.T) {
	var buf bytes.Buffer
	rows := []Row{
		{UID: 2, Subject: "带附件的邮件", FromName: "李四", Seen: false},
		{UID: 1, Subject: "plain", FromName: "", FromAddr: "bob@example.test", Seen: true},
	}
	PrintInbox(&buf, "INBOX", 2, rows, []string{"source: demo"})
	out := buf.String()

	for _, want := range []string{
		"# source: demo",
		"INBOX — 2 message(s) total, showing 2",
		"带附件的邮件",
		"plain",
		"李四",
		"bob", // display name falls back to the local part
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Every rendered line must fit a reasonable terminal width.
	for _, line := range strings.Split(out, "\n") {
		if w := DisplayWidth(line); w > 100 {
			t.Errorf("line too wide (%d cells): %q", w, line)
		}
	}
}

func TestPrintInboxEmpty(t *testing.T) {
	var buf bytes.Buffer
	PrintInbox(&buf, "INBOX", 0, nil, nil)
	if !strings.Contains(buf.String(), "(no messages)") {
		t.Errorf("empty listing = %q", buf.String())
	}
}

func TestOpenDemoProducesMessages(t *testing.T) {
	sess, err := OpenDemo()
	if err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	defer sess.Close()

	if sess.Source != SourceDemo {
		t.Errorf("source = %q, want %q", sess.Source, SourceDemo)
	}
	if len(sess.Notices) == 0 {
		t.Error("demo session should explain its provenance")
	}
	names, err := sess.Mailboxes()
	if err != nil {
		t.Fatalf("mailboxes: %v", err)
	}
	if len(names) == 0 {
		t.Error("no mailboxes from demo server")
	}
}

func TestSourceFlagsDemoWins(t *testing.T) {
	fs := newTestFlagSet(t)
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse([]string{"--demo"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	var stderr bytes.Buffer
	sess, code := src.Open(&stderr)
	if sess == nil {
		t.Fatalf("Open returned nil, code=%d stderr=%s", code, stderr.String())
	}
	defer sess.Close()
	if sess.Source != SourceDemo {
		t.Errorf("source = %q, want demo", sess.Source)
	}
}

func TestSourceFlagsDemoRealConflict(t *testing.T) {
	fs := newTestFlagSet(t)
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse([]string{"--demo", "--real"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	var stderr bytes.Buffer
	sess, code := src.Open(&stderr)
	if sess != nil {
		sess.Close()
		t.Fatal("expected no session")
	}
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}

func TestSourceFlagsRealWithoutCredentials(t *testing.T) {
	// Clearing both aliases must make --real fail cleanly rather than dial.
	t.Setenv("DUXMAIL_EMAIL", "")
	t.Setenv("DUXMAIL_PASSWORD", "")
	t.Setenv("DUXMAIL_TEST_EMAIL", "")
	t.Setenv("DUXMAIL_TEST_PASSWORD", "")

	fs := newTestFlagSet(t)
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse([]string{"--real"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	var stderr bytes.Buffer
	sess, code := src.Open(&stderr)
	if sess != nil {
		sess.Close()
		t.Fatal("expected no session without credentials")
	}
	if code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "credentials unavailable") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestSourceFlagsFallsBackWhenCredentialsRejected(t *testing.T) {
	// Point at a closed port so the connection is refused: the CLI must
	// report the skip once and still succeed against the fake server.
	t.Setenv("DUXMAIL_EMAIL", "bot@example.invalid")
	t.Setenv("DUXMAIL_PASSWORD", "not-a-real-password")
	t.Setenv("DUXMAIL_IMAP_HOST", "127.0.0.1")
	t.Setenv("DUXMAIL_IMAP_PORT", "1")
	t.Setenv("DUXMAIL_IMAP_SECURITY", "ssl")

	fs := newTestFlagSet(t)
	var src SourceFlags
	src.Bind(fs)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse: %v", err)
	}
	var stderr bytes.Buffer
	sess, code := src.Open(&stderr)
	if sess == nil {
		t.Fatalf("expected fallback session, code=%d stderr=%q", code, stderr.String())
	}
	defer sess.Close()
	if code != 0 {
		t.Errorf("exit code = %d, want 0 after fallback", code)
	}
	if sess.Source != SourceDemo {
		t.Errorf("source = %q, want demo after fallback", sess.Source)
	}
	if !strings.Contains(stderr.String(), "skipping the real account") {
		t.Errorf("expected a skip notice, got %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "127.0.0.1:1") {
		t.Errorf("expected the redacted reason, got %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "not-a-real-password") {
		t.Error("stderr leaked the password")
	}
}

func TestParseUint(t *testing.T) {
	if n, err := parseUint("42"); err != nil || n != 42 {
		t.Errorf("parseUint(42) = %d, %v", n, err)
	}
	for _, bad := range []string{"", "0", "-1", "abc", "1e3", "99999999999999999999"} {
		if _, err := parseUint(bad); err == nil {
			t.Errorf("parseUint(%q) should fail", bad)
		}
	}
}

// newTestFlagSet builds a quiet FlagSet for source-flag tests.
func newTestFlagSet(t *testing.T) *flag.FlagSet {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func TestSplitArgsAllowsFlagsAfterPositionals(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "")
	mailbox := fs.String("mailbox", "INBOX", "")
	var src SourceFlags
	src.Bind(fs)

	positional, err := parseArgs(fs, []string{"154", "--json", "--mailbox", "Sent", "--real"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(positional) != 1 || positional[0] != "154" {
		t.Errorf("positional = %v, want [154]", positional)
	}
	if !*asJSON || !src.Real || *mailbox != "Sent" {
		t.Errorf("flags not parsed: json=%v real=%v mailbox=%q", *asJSON, src.Real, *mailbox)
	}
}

func TestSplitArgsHandlesEqualsForm(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	mailbox := fs.String("mailbox", "INBOX", "")
	limit := fs.Int("limit", 0, "")

	positional, err := parseArgs(fs, []string{"--mailbox=Sent", "42", "--limit=7"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if *mailbox != "Sent" || *limit != 7 {
		t.Errorf("mailbox=%q limit=%d", *mailbox, *limit)
	}
	if len(positional) != 1 || positional[0] != "42" {
		t.Errorf("positional = %v", positional)
	}
}

func TestSplitArgsPreservesNegativeNonFlag(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var src SourceFlags
	src.Bind(fs)

	// A bare "-" is positional, not a flag.
	positional, err := parseArgs(fs, []string{"-", "x"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(positional) != 2 {
		t.Errorf("positional = %v, want two entries", positional)
	}
}
