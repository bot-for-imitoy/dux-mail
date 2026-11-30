package config

import (
	"os"
	"strings"
	"testing"
)

func clearAllowlist(t *testing.T) {
	t.Helper()
	// LookupEnv distinguishes "unset" from "set but empty", so the tests must
	// control that precisely.
	if err := os.Unsetenv("DUXMAIL_SEND_ALLOWLIST"); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultSendPolicySelfOnly(t *testing.T) {
	clearAllowlist(t)
	p := SendAllowlistFromEnv()

	if p.Source != "built-in default" {
		t.Errorf("source = %q", p.Source)
	}
	if len(p.Allowed) != 1 || p.Allowed[0] != "bot@imitoy.top" {
		t.Fatalf("default allowlist = %v", p.Allowed)
	}
	if !p.Permits("bot@imitoy.top") {
		t.Error("should permit the owner")
	}
	// Case-insensitive.
	if !p.Permits("BOT@IMITOY.TOP") {
		t.Error("permit check must ignore case")
	}
	if p.Permits("someone@elsewhere.test") {
		t.Error("must not permit an arbitrary address by default")
	}
}

func TestSendPolicyRejectsOutsideAllowlist(t *testing.T) {
	clearAllowlist(t)
	p := SendAllowlistFromEnv()

	err := p.CheckRecipients([]string{"victim@example.com"})
	if err == nil {
		t.Fatal("expected a rejection")
	}
	msg := err.Error()
	if !strings.Contains(msg, "victim@example.com") {
		t.Errorf("error should name the rejected address: %v", err)
	}
	if !strings.Contains(msg, "DUXMAIL_SEND_ALLOWLIST") {
		t.Errorf("error should explain how to widen the list: %v", err)
	}
}

func TestSendPolicyReportsEveryDeniedAddress(t *testing.T) {
	clearAllowlist(t)
	p := SendAllowlistFromEnv()

	err := p.CheckRecipients([]string{"a@x.test", "bot@imitoy.top", "b@y.test"})
	if err == nil {
		t.Fatal("expected a rejection")
	}
	for _, want := range []string{"a@x.test", "b@y.test"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should name %s: %v", want, err)
		}
	}
	// The permitted address must not be blamed.
	if strings.Contains(err.Error(), "bot@imitoy.top,") {
		t.Errorf("error names an allowed address: %v", err)
	}
}

func TestSendPolicyEnvOverride(t *testing.T) {
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", " a@x.test , b@y.test ,, ")
	p := SendAllowlistFromEnv()

	if len(p.Allowed) != 2 {
		t.Fatalf("allowed = %v, want two normalised entries", p.Allowed)
	}
	if !p.Permits("A@X.TEST") || !p.Permits("b@y.test") {
		t.Errorf("entries not normalised: %v", p.Allowed)
	}
	// Replacing the default means the owner address is no longer implicitly
	// allowed: an explicit list is authoritative.
	if p.Permits("bot@imitoy.top") {
		t.Error("an explicit allowlist must replace, not extend, the default")
	}
}

func TestSendPolicyEmptyEnvDisablesSending(t *testing.T) {
	t.Setenv("DUXMAIL_SEND_ALLOWLIST", "")
	p := SendAllowlistFromEnv()

	if len(p.Allowed) != 0 {
		t.Fatalf("allowed = %v, want none", p.Allowed)
	}
	err := p.CheckRecipients([]string{"bot@imitoy.top"})
	if err == nil {
		t.Fatal("an empty allowlist must disable sending entirely")
	}
	if !strings.Contains(err.Error(), "disabled") {
		t.Errorf("error should say sending is disabled: %v", err)
	}
	if !strings.Contains(p.Describe(), "disabled") {
		t.Errorf("Describe should report the disabled state: %q", p.Describe())
	}
}

func TestSendPolicyNoRecipients(t *testing.T) {
	clearAllowlist(t)
	p := SendAllowlistFromEnv()
	if err := p.CheckRecipients(nil); err == nil {
		t.Fatal("expected an error for an empty recipient list")
	}
}

func TestSendPolicyDescribeMentionsSource(t *testing.T) {
	clearAllowlist(t)
	p := SendAllowlistFromEnv()
	d := p.Describe()
	if !strings.Contains(d, "bot@imitoy.top") {
		t.Errorf("describe should list the allowed address: %q", d)
	}
	if !strings.Contains(d, "built-in default") {
		t.Errorf("describe should name the source: %q", d)
	}
}
