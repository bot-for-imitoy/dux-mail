package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// BackendKind identifies where a password came from.
type BackendKind string

const (
	// BackendKeyring means the Secret Service held the secret. Passwords here
	// are encrypted at rest by the desktop keyring daemon.
	BackendKeyring BackendKind = "keyring"
	// BackendFile means the password sits in a plain 0600 file. This is a
	// deliberate, loudly-announced downgrade: the secret is protected only by
	// filesystem permissions, not by encryption.
	BackendFile BackendKind = "file"
	// BackendEnv means the password came from an environment variable.
	BackendEnv BackendKind = "env"
)

// Backend describes the active credential store and why it was chosen.
type Backend struct {
	Kind BackendKind `json:"kind"`
	// Path is the credential file for BackendFile, empty otherwise.
	Path string `json:"path,omitempty"`
	// Reason explains a downgrade in operator-facing terms. Empty for the
	// keyring, which is the preferred backend.
	Reason string `json:"reason,omitempty"`
}

// Secure reports whether the backend protects secrets at rest.
func (b Backend) Secure() bool { return b.Kind == BackendKeyring }

// Warning returns the mandatory human-readable notice for a downgraded
// backend. It returns "" when the backend is the keyring.
//
// This string is surfaced in the daemon startup log and in `dmail status`
// so that nobody can believe a password is in the keyring when it is not.
func (b Backend) Warning() string {
	if b.Secure() {
		return ""
	}
	if b.Kind == BackendFile {
		return fmt.Sprintf(
			"credentials are stored in a local file, NOT in the keyring: %s "+
				"(unencrypted; requires 0600 permissions; readable by this user and by root)",
			b.Path)
	}
	if b.Kind == BackendEnv {
		return "credentials came from environment variables; they are not stored at rest " +
			"and will vanish when this process exits"
	}
	return "credential backend is unknown"
}

// SecretStore resolves passwords for accounts.
type SecretStore struct {
	backend Backend
	// lookup is injectable so tests can simulate keyring failures.
	lookup func(account string) (string, error)
}

const (
	// secretServiceName is the application name registered with Secret Service.
	secretServiceName = "dux-mail"
	// secretServiceTimeout bounds a single secret-tool invocation. A locked or
	// absent keyring must never hang the daemon.
	secretServiceTimeout = 4 * time.Second
)

// CredentialsPath is the plain-file fallback location.
func CredentialsPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "credentials"), nil
}

// OpenSecretStore selects the credential backend.
//
// Selection order:
//  1. DUXMAIL_PASSWORD in the environment (explicit, always wins).
//  2. Secret Service, but only if it can be reached *and* answers within
//     secretServiceTimeout. A hung or locked keyring is detected here rather
//     than at the first login.
//  3. The 0600 credentials file.
//
// Whenever 2 fails, the returned Backend carries a Reason and is not Secure:
// callers must announce the downgrade.
func OpenSecretStore() (*SecretStore, error) {
	// An explicit backend choice skips detection entirely. This keeps tests
	// deterministic and lets an operator pin the file backend on a machine
	// whose keyring is known to be broken.
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DUXMAIL_CREDENTIAL_BACKEND"))) {
	case "file":
		path, err := CredentialsPath()
		if err != nil {
			return nil, err
		}
		return &SecretStore{
			backend: Backend{
				Kind:   BackendFile,
				Path:   path,
				Reason: "DUXMAIL_CREDENTIAL_BACKEND=file was set explicitly",
			},
			lookup: fileLookup(path),
		}, nil
	case "keyring":
		return &SecretStore{
			backend: Backend{Kind: BackendKeyring, Reason: "DUXMAIL_CREDENTIAL_BACKEND=keyring was set explicitly"},
			lookup:  keyringLookup,
		}, nil
	}

	if v := strings.TrimSpace(os.Getenv("DUXMAIL_PASSWORD")); v != "" {
		return &SecretStore{
			backend: Backend{Kind: BackendEnv, Reason: "DUXMAIL_PASSWORD is set"},
			lookup:  envLookup,
		}, nil
	}

	probeErr := probeSecretService()
	if probeErr == nil {
		return &SecretStore{
			backend: Backend{Kind: BackendKeyring},
			lookup:  keyringLookup,
		}, nil
	}

	path, err := CredentialsPath()
	if err != nil {
		return nil, err
	}
	return &SecretStore{
		backend: Backend{Kind: BackendFile, Path: path, Reason: probeErr.Error()},
		lookup:  fileLookup(path),
	}, nil
}

// NewStoreWithBackend builds a store with an explicit backend and lookup.
//
// Production code obtains stores from OpenSecretStore; this constructor exists
// so that tests (and `dmail status`) can render and exercise each
// backend deterministically without touching the real keyring.
func NewStoreWithBackend(b Backend, lookup func(string) (string, error)) *SecretStore {
	return &SecretStore{backend: b, lookup: lookup}
}

// Backend returns the active backend description.
func (s *SecretStore) Backend() Backend { return s.backend }

// Password returns the stored password for an account e-mail address.
//
// The returned error never contains the secret itself.
func (s *SecretStore) Password(account string) (string, error) {
	pw, err := s.lookup(account)
	if err != nil {
		return "", fmt.Errorf("no password for %s in the %s store: %w",
			RedactEmail(account), s.backend.Kind, err)
	}
	if pw == "" {
		return "", fmt.Errorf("empty password for %s in the %s store",
			RedactEmail(account), s.backend.Kind)
	}
	return pw, nil
}

// SetPassword stores a password, migrating the account to the best available
// backend. It returns the backend that actually took the write.
func (s *SecretStore) SetPassword(account, password string) (Backend, error) {
	switch s.backend.Kind {
	case BackendKeyring:
		if err := keyringStore(account, password); err != nil {
			return s.backend, fmt.Errorf("store secret in keyring: %w", err)
		}
		return s.backend, nil
	default:
		path := s.backend.Path
		if path == "" {
			var err error
			if path, err = CredentialsPath(); err != nil {
				return s.backend, err
			}
		}
		if err := writeCredentialFile(path, account, password); err != nil {
			return s.backend, err
		}
		b := s.backend
		b.Path = path
		return b, nil
	}
}

// envLookup reads DUXMAIL_PASSWORD.
func envLookup(string) (string, error) {
	v := strings.TrimSpace(os.Getenv("DUXMAIL_PASSWORD"))
	if v == "" {
		return "", errors.New("DUXMAIL_PASSWORD is not set")
	}
	return v, nil
}

// probeSecretService checks that secret-tool can talk to the Secret Service.
//
// A lookup of a deliberately absent item is used: it must return quickly with
// "not found" (exit 1), which proves the service is reachable and unlocked
// enough to answer. A timeout or a D-Bus error means the keyring is unusable.
func probeSecretService() error {
	if _, err := exec.LookPath("secret-tool"); err != nil {
		return errors.New("secret-tool is not installed")
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return errors.New("no D-Bus session bus (DBUS_SESSION_BUS_ADDRESS is unset)")
	}

	cmd := exec.Command("secret-tool", "lookup", "service", secretServiceName, "probe", "1")
	out, err := runWithTimeout(cmd, secretServiceTimeout)
	if err == nil {
		// An existing probe item: the service definitely works.
		_ = out
		return nil
	}
	var exitErr *exitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 {
		// Exit 1 without output is secret-tool's "no such item", which still
		// proves the service responded.
		if strings.TrimSpace(exitErr.Stdout) == "" {
			return nil
		}
		return fmt.Errorf("secret service returned: %s", firstLine(exitErr.Stdout))
	}
	return err
}

// exitError captures a non-zero exit with its captured output.
type exitError struct {
	Code   int
	Stdout string
	Stderr string
}

func (e *exitError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = strings.TrimSpace(e.Stdout)
	}
	if msg == "" {
		msg = "no output"
	}
	return fmt.Sprintf("secret-tool exited %d: %s", e.Code, firstLine(msg))
}

// runWithTimeout runs cmd, killing it after d.
func runWithTimeout(cmd *exec.Cmd, d time.Duration) (string, error) {
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return out.String(), &exitError{
					Code:   ee.ExitCode(),
					Stdout: out.String(),
					Stderr: errb.String(),
				}
			}
			return out.String(), err
		}
		return out.String(), nil
	case <-time.After(d):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
		return "", fmt.Errorf("secret-tool timed out after %s (keyring locked or unavailable)", d)
	}
}

// keyringLookup reads a password from the Secret Service.
func keyringLookup(account string) (string, error) {
	cmd := exec.Command("secret-tool", "lookup",
		"service", secretServiceName, "account", account)
	out, err := runWithTimeout(cmd, secretServiceTimeout)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\n"), nil
}

// keyringStore writes a password to the Secret Service.
func keyringStore(account, password string) error {
	cmd := exec.Command("secret-tool", "store",
		"--label", "dux-mail: "+RedactEmail(account),
		"service", secretServiceName, "account", account)
	cmd.Stdin = strings.NewReader(password)
	_, err := runWithTimeout(cmd, secretServiceTimeout)
	return err
}

// fileLookup returns a lookup func reading the 0600 credentials file.
func fileLookup(path string) func(string) (string, error) {
	return func(account string) (string, error) {
		entries, err := readCredentialFile(path)
		if err != nil {
			return "", err
		}
		pw, ok := entries[account]
		if !ok {
			return "", fmt.Errorf("%s has no entry for %s",
				filepath.Base(path), RedactEmail(account))
		}
		return pw, nil
	}
}

// readCredentialFile parses the "email = password" file.
func readCredentialFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("credential file %s does not exist", path)
	}
	if err != nil {
		return nil, fmt.Errorf("read credential file: %w", err)
	}
	if info, statErr := os.Stat(path); statErr == nil {
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			return nil, fmt.Errorf("credential file %s has permissions %04o; refusing to read it (chmod 600)",
				path, perm)
		}
	}
	out := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("credential file line %d is not 'email = password'", i+1)
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(val)
	}
	return out, nil
}

// writeCredentialFile updates one entry, preserving the rest of the file.
func writeCredentialFile(path, account, password string) error {
	entries, err := readCredentialFile(path)
	if err != nil && !strings.Contains(err.Error(), "does not exist") {
		return err
	}
	if entries == nil {
		entries = map[string]string{}
	}
	entries[account] = password

	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sortStrings(keys)

	var b strings.Builder
	b.WriteString("# dux-mail credentials — UNENCRYPTED, protected by file permissions only.\n")
	b.WriteString("# Managed by `dmail accounts set-password`. Do not commit this file.\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "%s = %s\n", k, entries[k])
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create credential directory: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write credential file: %w", err)
	}
	// Ensure the mode survives regardless of umask.
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("chmod credential file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace credential file: %w", err)
	}
	return nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// Diagnose reports a problem with the credential store that makes it
// unusable or unsafe.
//
// A missing credential file is not an error: it simply means no password has
// been stored yet. A file whose mode is looser than 0600 *is* an error, and a
// malformed file is an error. Callers must surface this rather than treating
// every failure as "no password".
func (s *SecretStore) Diagnose() error {
	if s.backend.Kind != BackendFile {
		return nil
	}
	path := s.backend.Path
	if path == "" {
		var err error
		if path, err = CredentialsPath(); err != nil {
			return err
		}
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil // nothing stored yet, not a defect
	}
	if err != nil {
		return fmt.Errorf("credential file %s is not readable: %w", path, err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf(
			"credential file %s has permissions %04o; refusing to read it. "+
				"Run `chmod 600 %s` — dmail will not silently read a "+
				"world- or group-readable password file",
			path, perm, path)
	}
	if _, err := readCredentialFile(path); err != nil {
		return err
	}
	return nil
}
