// Package config holds account configuration and credential resolution for
// dux-mail.
//
// Configuration is layered: the TOML file (~/.config/dux-mail/config.toml)
// supplies accounts, environment variables may override or supply a single
// account, and passwords always come from the credential store.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Default endpoints for Alibaba enterprise mail (Qiye/Alimail).
const (
	DefaultIMAPHost = "imap.qiye.aliyun.com"
	DefaultIMAPPort = 993
	DefaultSMTPHost = "smtp.qiye.aliyun.com"
	DefaultSMTPPort = 465
)

// SecurityMode describes how a client connection is protected.
type SecurityMode string

const (
	SecurityTLS      SecurityMode = "ssl"      // implicit TLS (IMAPS / SMTPS)
	SecurityStartTLS SecurityMode = "starttls" // plaintext upgrade
	SecurityNone     SecurityMode = "none"     // plaintext (local test only)
)

// TLSInsecure reports whether certificate verification is disabled. Only
// honoured when explicitly requested via DUXMAIL_TLS_INSECURE=1.
func TLSInsecure() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("DUXMAIL_TLS_INSECURE")))
	return v == "1" || v == "true" || v == "yes"
}

// Account is a single mail account.
//
// The Password field is transient: it is filled in from the credential store
// at connect time and is never serialised. TOML tags deliberately omit it.
type Account struct {
	Name         string       `json:"name" toml:"name,omitempty"`
	Email        string       `json:"email" toml:"email"`
	Password     string       `json:"-" toml:"-"`
	IMAPHost     string       `json:"imap_host" toml:"imap_host,omitempty"`
	IMAPPort     int          `json:"imap_port" toml:"imap_port,omitempty"`
	IMAPSecurity SecurityMode `json:"imap_security" toml:"imap_security,omitempty"`
	SMTPHost     string       `json:"smtp_host" toml:"smtp_host,omitempty"`
	SMTPPort     int          `json:"smtp_port" toml:"smtp_port,omitempty"`
	SMTPSecurity SecurityMode `json:"smtp_security" toml:"smtp_security,omitempty"`
	// SMTPTLS mirrors SMTPSecurity for older JSON consumers.
	SMTPTLS bool `json:"smtp_tls" toml:"-"`
}

// IMAPAddr returns the host:port for the IMAP server.
func (a *Account) IMAPAddr() string {
	return fmt.Sprintf("%s:%d", a.IMAPHost, a.IMAPPort)
}

// SMTPAddr returns the host:port for the SMTP server.
func (a *Account) SMTPAddr() string {
	return fmt.Sprintf("%s:%d", a.SMTPHost, a.SMTPPort)
}

// Username is the login name, which for Alibaba enterprise mail is the full
// e-mail address.
func (a *Account) Username() string {
	if a.Name != "" && a.Email == "" {
		return a.Name
	}
	return a.Email
}

// firstEnv returns the first non-empty environment variable among names.
// parseSecurity maps a DUXMAIL_*_SECURITY value to a SecurityMode.
func parseSecurity(v string, defaultTLS bool) SecurityMode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "ssl", "tls", "imaps":
		return SecurityTLS
	case "starttls":
		return SecurityStartTLS
	case "none", "plain", "insecure":
		return SecurityNone
	}
	if defaultTLS {
		return SecurityTLS
	}
	return SecurityNone
}

// TLS returns the security mode as a bool for JSON/logging: true when the
// initial connection is already encrypted.
func (m SecurityMode) TLS() bool { return m == SecurityTLS }

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

func envInt(def int, names ...string) (int, error) {
	v := firstEnv(names...)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def, fmt.Errorf("invalid port %q in %s: %w", v, names[0], err)
	}
	return n, nil
}

// LoadFromEnv builds an account from DUXMAIL_* environment variables.
//
// The DUXMAIL_TEST_* aliases are accepted too, so a shell can export a
// credentials file wholesale, e.g. `set -a; . credentials.env; set +a`.
func LoadFromEnv() (*Account, error) {
	email := firstEnv("DUXMAIL_EMAIL", "DUXMAIL_TEST_EMAIL")
	password := firstEnv("DUXMAIL_PASSWORD", "DUXMAIL_TEST_PASSWORD")
	if email == "" {
		return nil, fmt.Errorf("no account configured: set DUXMAIL_EMAIL (and DUXMAIL_PASSWORD)")
	}
	if password == "" {
		return nil, fmt.Errorf("no password for %s: set DUXMAIL_PASSWORD", RedactEmail(email))
	}

	imapPort, err := envInt(DefaultIMAPPort, "DUXMAIL_IMAP_PORT", "DUXMAIL_TEST_IMAP_PORT")
	if err != nil {
		return nil, err
	}
	smtpPort, err := envInt(DefaultSMTPPort, "DUXMAIL_SMTP_PORT", "DUXMAIL_TEST_SMTP_PORT")
	if err != nil {
		return nil, err
	}

	acc := &Account{
		Name:         firstEnv("DUXMAIL_ACCOUNT_NAME"),
		Email:        email,
		Password:     password,
		IMAPHost:     firstEnv("DUXMAIL_IMAP_HOST", "DUXMAIL_TEST_IMAP_HOST"),
		IMAPPort:     imapPort,
		IMAPSecurity: parseSecurity(firstEnv("DUXMAIL_IMAP_SECURITY", "DUXMAIL_TEST_IMAP_SECURITY"), true),
		SMTPHost:     firstEnv("DUXMAIL_SMTP_HOST", "DUXMAIL_TEST_SMTP_HOST"),
		SMTPPort:     smtpPort,
		SMTPSecurity: parseSecurity(firstEnv("DUXMAIL_SMTP_SECURITY"), true),
	}
	acc.SMTPTLS = acc.SMTPSecurity != SecurityNone
	if acc.IMAPHost == "" {
		acc.IMAPHost = DefaultIMAPHost
	}
	if acc.SMTPHost == "" {
		acc.SMTPHost = DefaultSMTPHost
	}
	if acc.Name == "" {
		acc.Name = acc.Email
	}
	return acc, nil
}

// Resolver binds the configuration file, the environment and the credential
// store into a single place that answers "which account, and with what
// password".
//
// Precedence, most specific first:
//  1. explicit account key passed to Open (from --account)
//  2. DUXMAIL_EMAIL, which lets a shell drive a one-off account
//  3. general.default_account from config.toml
//  4. the first account in config.toml
type Resolver struct {
	mu    sync.Mutex // guards cfg mutations and config.toml writes
	cfg   *Config
	store *SecretStore
	path  string
}

// NewResolver loads config.toml (missing file is fine) and opens the
// credential store.
func NewResolver() (*Resolver, error) {
	path, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	store, err := OpenSecretStore()
	if err != nil {
		return nil, err
	}
	return &Resolver{cfg: cfg, store: store, path: path}, nil
}

// NewResolverAt is NewResolver with an explicit config path, for tests.
func NewResolverAt(path string) (*Resolver, error) {
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	store, err := OpenSecretStore()
	if err != nil {
		return nil, err
	}
	return &Resolver{cfg: cfg, store: store, path: path}, nil
}

// Config returns the loaded configuration.
func (r *Resolver) Config() *Config { return r.cfg }

// Path returns the config file path in use.
func (r *Resolver) Path() string { return r.path }

// Store returns the credential store.
func (r *Resolver) Store() *SecretStore { return r.store }

// Backend returns the active credential backend.
func (r *Resolver) Backend() Backend { return r.store.Backend() }

// envAccount builds an Account from DUXMAIL_* variables, if any are set.
func envAccount() (*Account, bool) {
	email := firstEnv("DUXMAIL_EMAIL", "DUXMAIL_TEST_EMAIL")
	if email == "" {
		return nil, false
	}
	imapPort, err := envInt(DefaultIMAPPort, "DUXMAIL_IMAP_PORT", "DUXMAIL_TEST_IMAP_PORT")
	if err != nil {
		imapPort = DefaultIMAPPort
	}
	smtpPort, err := envInt(DefaultSMTPPort, "DUXMAIL_SMTP_PORT", "DUXMAIL_TEST_SMTP_PORT")
	if err != nil {
		smtpPort = DefaultSMTPPort
	}
	acc := &Account{
		Name:         firstEnv("DUXMAIL_ACCOUNT_NAME"),
		Email:        email,
		Password:     firstEnv("DUXMAIL_PASSWORD", "DUXMAIL_TEST_PASSWORD"),
		IMAPHost:     firstEnv("DUXMAIL_IMAP_HOST", "DUXMAIL_TEST_IMAP_HOST"),
		IMAPPort:     imapPort,
		IMAPSecurity: parseSecurity(firstEnv("DUXMAIL_IMAP_SECURITY", "DUXMAIL_TEST_IMAP_SECURITY"), true),
		SMTPHost:     firstEnv("DUXMAIL_SMTP_HOST", "DUXMAIL_TEST_SMTP_HOST"),
		SMTPPort:     smtpPort,
		SMTPSecurity: parseSecurity(firstEnv("DUXMAIL_SMTP_SECURITY"), true),
	}
	acc.applyDefaults()
	acc.SMTPTLS = acc.SMTPSecurity != SecurityNone
	return acc, true
}

// Resolve picks an account and fills in its password.
//
// key may be empty, an e-mail address or an account name. The returned account
// always has Password set. Errors never contain secret material.
func (r *Resolver) Resolve(key string) (*Account, error) {
	var acc *Account
	switch {
	case key != "":
		if a, ok := r.cfg.Find(key); ok {
			copied := *a
			acc = &copied
			break
		}
		if e, ok := envAccount(); ok && (e.Email == key || e.Name == key) {
			acc = e
			break
		}
		return nil, fmt.Errorf("no account named %q in %s", RedactEmail(key), r.path)
	default:
		if e, ok := envAccount(); ok {
			acc = e
			break
		}
		if a, ok := r.cfg.Default(); ok {
			copied := *a
			acc = &copied
			break
		}
		return nil, fmt.Errorf("no account configured: write %s or set DUXMAIL_EMAIL", r.path)
	}

	if acc.Password == "" {
		pw, err := r.store.Password(acc.Email)
		if err != nil {
			return nil, err
		}
		acc.Password = pw
	}
	return acc, nil
}

// Accounts lists the configured accounts with a redacted summary, never
// including passwords.
func (r *Resolver) Accounts() []AccountSummary {
	out := make([]AccountSummary, 0, len(r.cfg.Accounts))
	def, _ := r.cfg.Default()
	for _, a := range r.cfg.Accounts {
		sum := AccountSummary{
			Name:         a.Name,
			Email:        RedactEmail(a.Email),
			IMAPHost:     a.IMAPHost,
			IMAPPort:     a.IMAPPort,
			IMAPSecurity: string(a.IMAPSecurity),
		}
		if def != nil && def.Email == a.Email {
			sum.Default = true
		}
		if _, err := r.store.Password(a.Email); err == nil {
			sum.HasPassword = true
		}
		out = append(out, sum)
	}
	return out
}

// AccountSummary is a password-free description of an account.
type AccountSummary struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	IMAPHost     string `json:"imap_host"`
	IMAPPort     int    `json:"imap_port"`
	IMAPSecurity string `json:"imap_security"`
	Default      bool   `json:"default"`
	HasPassword  bool   `json:"has_password"`
}
