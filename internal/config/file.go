package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config is the on-disk configuration file.
//
// Passwords are never stored here: they live in the credential store (see
// store.go), which is either the Secret Service or a 0600 file.
type Config struct {
	General  General   `toml:"general"`
	Accounts []Account `toml:"accounts"`
	// Folders caches each account's mailbox list, keyed by account e-mail.
	// It is written by the daemon and is safe to hand-edit: a role set here
	// wins over the name fallback, so a provider with non-standard folder
	// names can be corrected without code changes.
	Folders map[string]*FolderCache `toml:"folders,omitempty"`
	// Drafts remembers where each account's current draft lives, so a save can
	// replace it without asking the user for a UID. It is also the record that
	// a Message-ID reconciliation can rebuild.
	Drafts map[string]*DraftState `toml:"drafts,omitempty"`
}

// General holds process-wide settings.
type General struct {
	// DefaultAccount names the account used when a request does not pick one.
	DefaultAccount string `toml:"default_account"`
	// PollInterval is the IMAP poll period for new mail, in seconds.
	PollInterval int `toml:"poll_interval"`
}

// DefaultPollInterval is used when the config does not specify one.
const DefaultPollInterval = 60

// ConfigDir returns ~/.config/dux-mail, honouring XDG_CONFIG_HOME.
func ConfigDir() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "dux-mail"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "dux-mail"), nil
}

// DefaultPath is the config file location.
func DefaultPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// Load reads the config from path. A missing file is not an error: it yields
// an empty config so that environment variables can still drive the client.
func Load(path string) (*Config, error) {
	cfg := &Config{}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

// validate normalises accounts and rejects duplicates.
func (c *Config) validate() error {
	seen := map[string]bool{}
	for i := range c.Accounts {
		a := &c.Accounts[i]
		if a.Email == "" {
			return fmt.Errorf("accounts[%d]: email is required", i)
		}
		if seen[a.Email] {
			return fmt.Errorf("accounts[%d]: duplicate email %q", i, a.Email)
		}
		seen[a.Email] = true
		a.applyDefaults()
	}
	if c.General.DefaultAccount != "" && !seen[c.General.DefaultAccount] {
		return fmt.Errorf("general.default_account %q is not a configured account", c.General.DefaultAccount)
	}
	if c.General.PollInterval <= 0 {
		c.General.PollInterval = DefaultPollInterval
	}
	return nil
}

// applyDefaults fills provider defaults for optional fields.
func (a *Account) applyDefaults() {
	if a.Name == "" {
		a.Name = a.Email
	}
	if a.IMAPHost == "" {
		a.IMAPHost = DefaultIMAPHost
	}
	if a.IMAPPort == 0 {
		a.IMAPPort = DefaultIMAPPort
	}
	if a.IMAPSecurity == "" {
		a.IMAPSecurity = SecurityTLS
	}
	if a.SMTPHost == "" {
		a.SMTPHost = DefaultSMTPHost
	}
	if a.SMTPPort == 0 {
		a.SMTPPort = DefaultSMTPPort
	}
	a.SMTPTLS = a.SMTPSecurity != SecurityNone
}

// Save writes the config to path with 0600 permissions, creating the directory.
func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	var b strings.Builder
	enc := toml.NewEncoder(&b)
	if err := enc.Encode(c); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// Find returns the account with the given email or name.
func (c *Config) Find(key string) (*Account, bool) {
	for i := range c.Accounts {
		if c.Accounts[i].Email == key || c.Accounts[i].Name == key {
			return &c.Accounts[i], true
		}
	}
	return nil, false
}

// Default returns the default account, or the first one if no default is set.
func (c *Config) Default() (*Account, bool) {
	if c.General.DefaultAccount != "" {
		return c.Find(c.General.DefaultAccount)
	}
	if len(c.Accounts) > 0 {
		return &c.Accounts[0], true
	}
	return nil, false
}

// Emails lists the configured account addresses.
func (c *Config) Emails() []string {
	out := make([]string, 0, len(c.Accounts))
	for _, a := range c.Accounts {
		out = append(out, a.Email)
	}
	return out
}
