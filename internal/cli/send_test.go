package cli

import (
	"flag"
	"io"
	"os"
	"strings"
	"testing"

	"duxmail/internal/config"
	"duxmail/internal/mail"
)

// clearAllowlistEnv removes every send-related variable so a test starts from
// the built-in policy.
func clearAllowlistEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL",
		"DUXMAIL_TEST_PASSWORD", "DUXMAIL_SEND_ALLOWLIST",
	} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

// setEmptyAllowlist explicitly configures "deny everything", which is distinct
// from leaving the variable unset.
func setEmptyAllowlist(t *testing.T) {
	t.Helper()
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", "")
}

func TestSplitAddressList(t *testing.T) {
	cases := map[string][]string{
		"":                         nil,
		"a@x.test":                 {"a@x.test"},
		"a@x.test, b@y.test":       {"a@x.test", "b@y.test"},
		" a@x.test ,, b@y.test , ": {"a@x.test", "b@y.test"},
		"a@x.test;b@y.test":        {"a@x.test", "b@y.test"},
	}
	for in, want := range cases {
		got := splitAddressList(in)
		if len(got) != len(want) {
			t.Errorf("splitAddressList(%q) = %v, want %v", in, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("splitAddressList(%q)[%d] = %q, want %q", in, i, got[i], want[i])
			}
		}
	}
}

// TestSendRefusesWithoutConfirmation is safety rule 3: without --yes the tool
// must refuse before doing anything observable.
func TestSendRefusesWithoutConfirmation(t *testing.T) {
	clearAllowlistEnv(t)
	// An account is configured so the run reaches the confirmation gate; no
	// connection is attempted because --yes is absent.
	t.Setenv("DUXMAIL_EMAIL", "bot@imitoy.top")
	t.Setenv("DUXMAIL_PASSWORD", "unused")
	t.Setenv("DUXMAIL_SMTP_HOST", "127.0.0.1")
	t.Setenv("DUXMAIL_SMTP_PORT", "1")

	var stdout, stderr strings.Builder
	code := runSend([]string{
		"--to", "bot@imitoy.top",
		"--subject", "should not send",
		"--body", "body",
	}, &stdout, &stderr)

	if code == 0 {
		t.Fatal("send must fail without --yes")
	}
	msg := stderr.String()
	if !strings.Contains(msg, "--yes") {
		t.Errorf("error should tell the user about --yes: %q", msg)
	}
	if !strings.Contains(msg, "confirm") {
		t.Errorf("error should mention confirmation: %q", msg)
	}
}

// TestSendRefusesOutsideAllowlist is safety rule 1.
func TestSendRefusesOutsideAllowlist(t *testing.T) {
	clearAllowlistEnv(t)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", "bot@imitoy.top")

	var stdout, stderr strings.Builder
	code := runSend([]string{
		"--to", "stranger@example.com",
		"--subject", "nope",
		"--body", "nope",
		"--yes",
		"--dry-run",
	}, &stdout, &stderr)

	if code == 0 {
		t.Fatal("send must refuse a recipient outside the allowlist")
	}
	msg := stderr.String()
	if !strings.Contains(msg, "stranger@example.com") {
		t.Errorf("error should name the rejected address: %q", msg)
	}
	if !strings.Contains(msg, "DUXMAIL_SEND_ALLOWLIST") {
		t.Errorf("error should explain the override: %q", msg)
	}
}

// TestSendRejectsEmptyAllowlist checks the "deny everything" configuration.
func TestSendRejectsEmptyAllowlist(t *testing.T) {
	clearAllowlistEnv(t)
	setEmptyAllowlist(t)

	var stdout, stderr strings.Builder
	code := runSend([]string{
		"--to", "bot@imitoy.top",
		"--subject", "nope",
		"--body", "nope",
		"--yes",
		"--dry-run",
	}, &stdout, &stderr)

	if code == 0 {
		t.Fatal("send must refuse when the allowlist is empty")
	}
	if !strings.Contains(stderr.String(), "disabled") {
		t.Errorf("error should say sending is disabled: %q", stderr.String())
	}
}

// TestDryRunPrintsMessageWithoutSending is safety rule 2.
func TestDryRunPrintsMessageWithoutSending(t *testing.T) {
	clearAllowlistEnv(t)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", "bot@imitoy.top")
	// A bogus SMTP host proves no connection is attempted in dry-run mode.
	t.Setenv("DUXMAIL_EMAIL", "bot@imitoy.top")
	t.Setenv("DUXMAIL_PASSWORD", "not-used-in-dry-run")
	t.Setenv("DUXMAIL_SMTP_HOST", "127.0.0.1")
	t.Setenv("DUXMAIL_SMTP_PORT", "1")

	var stdout, stderr strings.Builder
	code := runSend([]string{
		"--to", "bot@imitoy.top",
		"--subject", "[dmail test] dry run",
		"--body", "dry run body, 中文内容",
		"--yes",
		"--dry-run",
	}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("dry run failed with %d: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Subject:") && !strings.Contains(out, "Subject: [dmail test] dry run") {
		t.Errorf("dry run should print the rendered headers:\n%s", out)
	}
	if !strings.Contains(out, "dry run") {
		t.Errorf("dry run output missing the subject:\n%s", out)
	}
	// The full MIME must be present so the user can inspect it.
	if !strings.Contains(strings.ToLower(out), "content-type:") {
		t.Errorf("dry run should print the MIME body:\n%s", out)
	}
}

// TestDryRunMasksNoSecret verifies the rendered output never carries a password.
func TestDryRunMasksNoSecret(t *testing.T) {
	clearAllowlistEnv(t)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", "bot@imitoy.top")
	secret := "super-secret-smtp-password"
	t.Setenv("DUXMAIL_EMAIL", "bot@imitoy.top")
	t.Setenv("DUXMAIL_PASSWORD", secret)

	var stdout, stderr strings.Builder
	_ = runSend([]string{
		"--to", "bot@imitoy.top",
		"--subject", "leak check",
		"--body", "body",
		"--yes", "--dry-run",
	}, &stdout, &stderr)

	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Error("dry run leaked the SMTP password")
	}
}

// TestSendSummaryFields checks the pre-flight summary contents.
func TestSendSummaryFields(t *testing.T) {
	clearAllowlistEnv(t)
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", "bot@imitoy.top")

	sender := mail.NewSender(&config.Account{Email: "bot@imitoy.top"})
	sum, err := sender.Summarise(&mail.Outgoing{
		From:    "bot@imitoy.top",
		To:      []string{"bot@imitoy.top"},
		Subject: "s",
		Body:    "12345",
	})
	if err != nil {
		t.Fatalf("summarise: %v", err)
	}
	if sum.Subject != "s" || len(sum.To) != 1 || sum.Attachments != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if sum.TotalBytes != 5 {
		t.Errorf("total bytes = %d, want 5", sum.TotalBytes)
	}
	if !strings.Contains(sum.Allowlist, "bot@imitoy.top") {
		t.Errorf("summary should carry the allowlist: %q", sum.Allowlist)
	}
}

// TestHumanBytes keeps the size display sane.
func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{
		0:       "0 B",
		512:     "512 B",
		1536:    "1.5 KiB",
		1048576: "1.0 MiB",
	}
	for in, want := range cases {
		if got := mail.HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

// newTestFlagSet is defined in render_test.go; this keeps the reference local
// so the file compiles standalone.
var _ = flag.ErrHelp
var _ io.Writer
