package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolateConfig points XDG_CONFIG_HOME at a temp dir and clears DUXMAIL_*.
func isolateConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, k := range []string{
		"DUXMAIL_EMAIL", "DUXMAIL_PASSWORD", "DUXMAIL_TEST_EMAIL", "DUXMAIL_TEST_PASSWORD",
		"DUXMAIL_IMAP_HOST", "DUXMAIL_IMAP_PORT", "DUXMAIL_IMAP_SECURITY",
		"DUXMAIL_SMTP_HOST", "DUXMAIL_SMTP_PORT", "DUXMAIL_SMTP_SECURITY",
		"DUXMAIL_ACCOUNT_NAME", "DUXMAIL_CREDENTIAL_BACKEND", "DBUS_SESSION_BUS_ADDRESS",
	} {
		t.Setenv(k, "")
	}
	_ = os.Unsetenv("DUXMAIL_CREDENTIAL_BACKEND")
	_ = os.Unsetenv("DBUS_SESSION_BUS_ADDRESS")
	return dir
}

func TestConfigRoundTrip(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "dux-mail", "config.toml")

	cfg := &Config{
		General: General{DefaultAccount: "a@example.test", PollInterval: 30},
		Accounts: []Account{
			{Email: "a@example.test", Name: "A"},
			{Email: "b@example.test", IMAPHost: "imap.b.test", IMAPPort: 143, IMAPSecurity: SecurityStartTLS},
		},
	}
	if err := cfg.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("stat: %v", err)
	} else if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config permissions = %04o, want 0600", perm)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got.Accounts) != 2 {
		t.Fatalf("accounts = %d, want 2", len(got.Accounts))
	}
	if got.Accounts[0].IMAPHost != DefaultIMAPHost {
		t.Errorf("defaults not applied: %q", got.Accounts[0].IMAPHost)
	}
	if got.Accounts[1].IMAPSecurity != SecurityStartTLS {
		t.Errorf("security = %q", got.Accounts[1].IMAPSecurity)
	}
	if got.General.PollInterval != 30 {
		t.Errorf("poll interval = %d", got.General.PollInterval)
	}

	// The saved file must never contain a password key.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(data), "password") {
		t.Errorf("config file mentions a password:\n%s", data)
	}
}

func TestConfigMissingFileIsEmpty(t *testing.T) {
	dir := isolateConfig(t)
	cfg, err := Load(filepath.Join(dir, "nope.toml"))
	if err != nil {
		t.Fatalf("missing config should not error: %v", err)
	}
	if len(cfg.Accounts) != 0 {
		t.Errorf("expected no accounts, got %d", len(cfg.Accounts))
	}
}

func TestConfigRejectsDuplicates(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "config.toml")
	body := `[[accounts]]
email = "dup@example.test"

[[accounts]]
email = "dup@example.test"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected a duplicate-account error")
	}
}

func TestConfigRejectsUnknownDefault(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "config.toml")
	body := `[general]
default_account = "ghost@example.test"

[[accounts]]
email = "a@example.test"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected an error for an unknown default account")
	}
}

func TestCredentialFileRoundTripAndPermissions(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "credentials")

	if err := writeCredentialFile(path, "a@example.test", "pw-one"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := writeCredentialFile(path, "b@example.test", "pw-two"); err != nil {
		t.Fatalf("write second: %v", err)
	}

	entries, err := readCredentialFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if entries["a@example.test"] != "pw-one" || entries["b@example.test"] != "pw-two" {
		t.Errorf("entries = %v", entries)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("credential file permissions = %04o, want 0600", perm)
	}

	// Overwriting must preserve the other entry.
	if err := writeCredentialFile(path, "a@example.test", "pw-new"); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	entries, _ = readCredentialFile(path)
	if entries["a@example.test"] != "pw-new" || entries["b@example.test"] != "pw-two" {
		t.Errorf("entries after overwrite = %v", entries)
	}
}

func TestCredentialFileRejectsLoosePermissions(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "credentials")
	if err := os.WriteFile(path, []byte("a@example.test = secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := readCredentialFile(path)
	if err == nil {
		t.Fatal("expected a permission error for a 0644 credential file")
	}
	if !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("error should say how to fix it: %v", err)
	}
}

func TestBackendWarningIsExplicit(t *testing.T) {
	file := Backend{Kind: BackendFile, Path: "/home/u/.config/dux-mail/credentials"}
	w := file.Warning()
	for _, want := range []string{"NOT in the keyring", "/home/u/.config/dux-mail/credentials", "0600", "unencrypted"} {
		if !strings.Contains(w, want) {
			t.Errorf("file-backend warning missing %q: %s", want, w)
		}
	}
	if file.Secure() {
		t.Error("file backend must not report Secure")
	}

	keyring := Backend{Kind: BackendKeyring}
	if !keyring.Secure() {
		t.Error("keyring backend must report Secure")
	}
	if keyring.Warning() != "" {
		t.Errorf("keyring backend should have no warning, got %q", keyring.Warning())
	}
}

func TestSecretStoreFileBackend(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "credentials")

	store := NewStoreWithBackend(
		Backend{Kind: BackendFile, Path: path, Reason: "test"},
		fileLookup(path),
	)

	if _, err := store.Password("missing@example.test"); err == nil {
		t.Fatal("expected an error for a missing entry")
	} else if strings.Contains(err.Error(), "missing@example.test") {
		t.Errorf("error should redact the address: %v", err)
	}

	if _, err := store.SetPassword("a@example.test", "s3cret-value"); err != nil {
		t.Fatalf("set: %v", err)
	}
	pw, err := store.Password("a@example.test")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if pw != "s3cret-value" {
		t.Errorf("password = %q", pw)
	}
}

func TestPasswordErrorNeverContainsSecret(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "credentials")
	secret := "do-not-leak-this-value"

	store := NewStoreWithBackend(
		Backend{Kind: BackendFile, Path: path},
		func(string) (string, error) { return "", errors.New("backend unavailable") },
	)
	if _, err := store.Password("a@example.test"); err == nil {
		t.Fatal("expected an error")
	} else if strings.Contains(err.Error(), secret) {
		t.Errorf("error leaked a secret: %v", err)
	}
}

func TestBackendOverrideViaEnv(t *testing.T) {
	isolateConfig(t)
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")
	t.Setenv("DUXMAIL_PASSWORD", "env-password")
	// An explicit backend wins over the environment password so that tests and
	// operators get deterministic behaviour.
	store, err := OpenSecretStore()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if store.Backend().Kind != BackendFile {
		t.Errorf("backend = %q, want file", store.Backend().Kind)
	}
}

func TestResolverPrecedence(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "dux-mail", "config.toml")
	cfg := &Config{
		General: General{DefaultAccount: "default@example.test"},
		Accounts: []Account{
			{Email: "default@example.test"},
			{Email: "other@example.test"},
		},
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	// Seed the credential file the file backend will read.
	if err := writeCredentialFile(filepath.Join(dir, "dux-mail", "credentials"),
		"default@example.test", "pw-default"); err != nil {
		t.Fatal(err)
	}
	if err := writeCredentialFile(filepath.Join(dir, "dux-mail", "credentials"),
		"other@example.test", "pw-other"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")

	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("resolver: %v", err)
	}

	acc, err := res.Resolve("")
	if err != nil {
		t.Fatalf("resolve default: %v", err)
	}
	if acc.Email != "default@example.test" || acc.Password != "pw-default" {
		t.Errorf("default account = %q / %q", acc.Email, acc.Password)
	}

	acc, err = res.Resolve("other@example.test")
	if err != nil {
		t.Fatalf("resolve by email: %v", err)
	}
	if acc.Password != "pw-other" {
		t.Errorf("resolved password = %q", acc.Password)
	}

	if _, err := res.Resolve("ghost@example.test"); err == nil {
		t.Fatal("expected an error for an unknown account")
	}
}

func TestResolverEnvOverridesFile(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "dux-mail", "config.toml")
	cfg := &Config{Accounts: []Account{{Email: "file@example.test"}}}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DUXMAIL_EMAIL", "env@example.test")
	t.Setenv("DUXMAIL_PASSWORD", "env-pw")
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")

	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("resolver: %v", err)
	}
	acc, err := res.Resolve("")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if acc.Email != "env@example.test" {
		t.Errorf("env account should win, got %q", acc.Email)
	}
	if acc.Password != "env-pw" {
		t.Errorf("password = %q", acc.Password)
	}
}

func TestResolverNoAccounts(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "empty.toml")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")

	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatalf("resolver: %v", err)
	}
	if _, err := res.Resolve(""); err == nil {
		t.Fatal("expected an error when nothing is configured")
	} else if !strings.Contains(err.Error(), "no account configured") {
		t.Errorf("error = %v", err)
	}
}

func TestAccountsSummaryHidesPasswords(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "dux-mail", "config.toml")
	cfg := &Config{Accounts: []Account{{Email: "a@example.test"}}}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := writeCredentialFile(filepath.Join(dir, "dux-mail", "credentials"),
		"a@example.test", "top-secret"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DUXMAIL_CREDENTIAL_BACKEND", "file")

	res, err := NewResolverAt(path)
	if err != nil {
		t.Fatal(err)
	}
	sums := res.Accounts()
	if len(sums) != 1 {
		t.Fatalf("summaries = %d", len(sums))
	}
	if sums[0].Email != "*@example.test" {
		t.Errorf("email not redacted: %q", sums[0].Email)
	}
	if !sums[0].HasPassword {
		t.Error("HasPassword should be true")
	}
}

// TestDiagnoseRejectsLoosePermissions locks down the behaviour that matters for
// `dmail status`: a credential file wider than 0600 must be reported as an
// error, not silently treated as "no password stored".
func TestDiagnoseRejectsLoosePermissions(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "credentials")
	if err := os.WriteFile(path, []byte("a@example.test = hunter2-example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewStoreWithBackend(
		Backend{Kind: BackendFile, Path: path},
		fileLookup(path),
	)

	err := store.Diagnose()
	if err == nil {
		t.Fatal("Diagnose must reject a 0644 credential file")
	}
	msg := err.Error()
	if !strings.Contains(msg, "0644") {
		t.Errorf("error should name the actual mode: %v", err)
	}
	if !strings.Contains(msg, "chmod 600") {
		t.Errorf("error should tell the user how to fix it: %v", err)
	}
	if strings.Contains(msg, "hunter2-example") {
		t.Errorf("error leaked the password: %v", err)
	}

	// The reader must refuse it too, so no code path reads a loose file.
	if _, err := store.Password("a@example.test"); err == nil {
		t.Fatal("Password must refuse a loose credential file")
	}

	// Tightening the mode makes the same store healthy.
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Diagnose(); err != nil {
		t.Errorf("Diagnose should pass after chmod 600: %v", err)
	}
	if pw, err := store.Password("a@example.test"); err != nil || pw != "hunter2-example" {
		t.Errorf("Password after chmod = %q, %v", pw, err)
	}
}

// TestDiagnoseAllowsMissingFile keeps a fresh install quiet.
func TestDiagnoseAllowsMissingFile(t *testing.T) {
	dir := isolateConfig(t)
	store := NewStoreWithBackend(
		Backend{Kind: BackendFile, Path: filepath.Join(dir, "nope")},
		func(string) (string, error) { return "", errors.New("missing") },
	)
	if err := store.Diagnose(); err != nil {
		t.Errorf("a missing credential file is not an error: %v", err)
	}
}

// TestDiagnoseRejectsMalformedFile catches a corrupt credential file early.
func TestDiagnoseRejectsMalformedFile(t *testing.T) {
	dir := isolateConfig(t)
	path := filepath.Join(dir, "credentials")
	if err := os.WriteFile(path, []byte("this line has no equals sign\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStoreWithBackend(Backend{Kind: BackendFile, Path: path}, fileLookup(path))
	if err := store.Diagnose(); err == nil {
		t.Fatal("Diagnose must reject a malformed credential file")
	}
}

// TestDiagnoseIgnoresKeyring keeps the check scoped to the file backend.
func TestDiagnoseIgnoresKeyring(t *testing.T) {
	store := NewStoreWithBackend(
		Backend{Kind: BackendKeyring},
		func(string) (string, error) { return "pw", nil },
	)
	if err := store.Diagnose(); err != nil {
		t.Errorf("keyring backend needs no file checks: %v", err)
	}
}
