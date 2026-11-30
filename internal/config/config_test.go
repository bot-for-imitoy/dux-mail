package config

import (
	"strings"
	"testing"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD",
		"DUXMAIL_IMAP_HOST", "DUXMAIL_TEST_IMAP_HOST", "DUXMAIL_IMAP_PORT", "DUXMAIL_TEST_IMAP_PORT",
		"DUXMAIL_IMAP_SECURITY", "DUXMAIL_SMTP_HOST", "DUXMAIL_SMTP_PORT",
		"DUXMAIL_ACCOUNT_NAME", "DUXMAIL_TLS_INSECURE",
	} {
		t.Setenv(k, "")
	}
}

func TestLoadFromEnvMissing(t *testing.T) {
	clearEnv(t)
	if _, err := LoadFromEnv(); err == nil {
		t.Fatal("expected an error when no account is configured")
	} else if !strings.Contains(err.Error(), "DUXMAIL_EMAIL") {
		t.Errorf("error should name the variable: %v", err)
	}
}

func TestLoadFromEnvDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("DUXMAIL_EMAIL", "bot@example.test")
	t.Setenv("DUXMAIL_PASSWORD", "secret-value")

	acc, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv: %v", err)
	}
	if acc.IMAPHost != DefaultIMAPHost || acc.IMAPPort != DefaultIMAPPort {
		t.Errorf("imap = %s:%d, want %s:%d", acc.IMAPHost, acc.IMAPPort, DefaultIMAPHost, DefaultIMAPPort)
	}
	if acc.SMTPHost != DefaultSMTPHost || acc.SMTPPort != DefaultSMTPPort {
		t.Errorf("smtp = %s:%d, want %s:%d", acc.SMTPHost, acc.SMTPPort, DefaultSMTPHost, DefaultSMTPPort)
	}
	if acc.IMAPSecurity != SecurityTLS {
		t.Errorf("default imap security = %q, want ssl", acc.IMAPSecurity)
	}
	if acc.Username() != "bot@example.test" {
		t.Errorf("username = %q", acc.Username())
	}
	if acc.IMAPAddr() != "imap.qiye.aliyun.com:993" {
		t.Errorf("imap addr = %q", acc.IMAPAddr())
	}
}

func TestLoadFromEnvOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("DUXMAIL_EMAIL", "bot@example.test")
	t.Setenv("DUXMAIL_PASSWORD", "secret-value")
	t.Setenv("DUXMAIL_IMAP_HOST", "127.0.0.1")
	t.Setenv("DUXMAIL_IMAP_PORT", "1143")
	t.Setenv("DUXMAIL_IMAP_SECURITY", "none")

	acc, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv: %v", err)
	}
	if acc.IMAPAddr() != "127.0.0.1:1143" {
		t.Errorf("imap addr = %q", acc.IMAPAddr())
	}
	if acc.IMAPSecurity != SecurityNone {
		t.Errorf("security = %q, want none", acc.IMAPSecurity)
	}
}

func TestLoadFromEnvTestAliases(t *testing.T) {
	clearEnv(t)
	// Only the DUXMAIL_TEST_* aliases, as written by the credentials file.
	t.Setenv("DUXMAIL_TEST_EMAIL", "bot@example.test")
	t.Setenv("DUXMAIL_TEST_PASSWORD", "secret-value")

	acc, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv: %v", err)
	}
	if acc.Email != "bot@example.test" || acc.Password != "secret-value" {
		t.Errorf("aliases not honoured: %q", acc.Email)
	}
}

func TestLoadFromEnvBadPort(t *testing.T) {
	clearEnv(t)
	t.Setenv("DUXMAIL_EMAIL", "bot@example.test")
	t.Setenv("DUXMAIL_PASSWORD", "secret-value")
	t.Setenv("DUXMAIL_IMAP_PORT", "not-a-port")
	if _, err := LoadFromEnv(); err == nil {
		t.Fatal("expected an error for a malformed port")
	}
}

func TestLoadFromEnvMissingPassword(t *testing.T) {
	clearEnv(t)
	t.Setenv("DUXMAIL_EMAIL", "bot@example.test")
	_, err := LoadFromEnv()
	if err == nil {
		t.Fatal("expected an error without a password")
	}
	// The address is redacted in the message.
	if strings.Contains(err.Error(), "bot@example.test") {
		t.Errorf("error exposes the full address: %v", err)
	}
}

func TestRedactEmail(t *testing.T) {
	cases := map[string]string{
		"bot@imitoy.top": "b***@imitoy.top",
		"a@b.c":          "*@b.c",
		"":               "***",
		"nodomain":       "n***",
	}
	for in, want := range cases {
		if got := RedactEmail(in); got != want {
			t.Errorf("RedactEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactSecret(t *testing.T) {
	if got := RedactSecret(""); got != "<empty>" {
		t.Errorf("empty secret = %q", got)
	}
	got := RedactSecret("0123456789")
	if strings.Contains(got, "0123456789") {
		t.Errorf("secret leaked: %q", got)
	}
	if !strings.Contains(got, "10 chars") {
		t.Errorf("length not reported: %q", got)
	}
}

func TestMaskSecrets(t *testing.T) {
	msg := "login failed for hunter2 (hunter2)"
	got := MaskSecrets(msg, "hunter2")
	if strings.Contains(got, "hunter2") {
		t.Errorf("secret leaked: %q", got)
	}
	if !strings.Contains(got, "<redacted>") {
		t.Errorf("no placeholder: %q", got)
	}
	// Short values are not masked: replacing them would mangle unrelated text.
	if got := MaskSecrets("abc", "ab"); got != "abc" {
		t.Errorf("short secret should be ignored, got %q", got)
	}
}

func TestTLSInsecure(t *testing.T) {
	clearEnv(t)
	if TLSInsecure() {
		t.Error("TLSInsecure should default to false")
	}
	t.Setenv("DUXMAIL_TLS_INSECURE", "1")
	if !TLSInsecure() {
		t.Error("TLSInsecure should honour =1")
	}
}
