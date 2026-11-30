// Package config holds account configuration and credential resolution for
// dux-mail.
//
// Phase 1 only reads configuration from the environment. Phase 2 will add a
// TOML config file and a Secret Service / keyring fallback chain.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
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
type Account struct {
	Name         string       `json:"name"`
	Email        string       `json:"email"`
	Password     string       `json:"-"`
	IMAPHost     string       `json:"imap_host"`
	IMAPPort     int          `json:"imap_port"`
	IMAPSecurity SecurityMode `json:"imap_security"`
	SMTPHost     string       `json:"smtp_host"`
	SMTPPort     int          `json:"smtp_port"`
	SMTPTLS      bool         `json:"smtp_tls"`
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
		SMTPTLS:      true,
	}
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
