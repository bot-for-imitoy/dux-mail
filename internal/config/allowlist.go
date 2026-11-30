package config

import (
	"fmt"
	"os"
	"strings"
)

// DefaultSendAllowlist is the only recipient dmail will send to unless the
// operator widens it explicitly.
//
// This is a deliberate safety default: dmail is being wired up against a real
// mailbox, and an accidental send to an arbitrary address (a mistyped domain, a
// pasted list, a script bug) is not recoverable. Sending only to yourself is
// useful for end-to-end tests and harmless otherwise.
const DefaultSendAllowlist = "bot@imitoy.top"

// SendPolicy controls who dmail is allowed to send mail to.
type SendPolicy struct {
	// Allowed holds the permitted recipient addresses, lower-cased.
	Allowed []string
	// Source describes where the list came from, for logs and status output.
	Source string
}

// DefaultSendPolicy returns the built-in policy: send to yourself only.
func DefaultSendPolicy() SendPolicy {
	return SendPolicy{Allowed: []string{strings.ToLower(DefaultSendAllowlist)}, Source: "built-in default"}
}

// SendAllowlistFromEnv builds the send policy for the current process.
//
// DUXMAIL_SEND_ALLOWLIST replaces the default entirely (comma-separated). It is
// never merged with the default: an operator who sets it wants exactly that
// set, and silently keeping a hidden extra recipient would be surprising.
//
// DUXMAIL_SEND_ALLOWLIST=... with an empty value is treated as "deny all",
// which is a useful way to disable sending entirely.
func SendAllowlistFromEnv() SendPolicy {
	raw, ok := os.LookupEnv("DUXMAIL_SEND_ALLOWLIST")
	if !ok {
		return DefaultSendPolicy()
	}
	policy := SendPolicy{Source: "DUXMAIL_SEND_ALLOWLIST"}
	for _, part := range strings.Split(raw, ",") {
		addr := strings.ToLower(strings.TrimSpace(part))
		if addr == "" {
			continue
		}
		policy.Allowed = append(policy.Allowed, addr)
	}
	return policy
}

// Permits reports whether addr may be sent to.
func (p SendPolicy) Permits(addr string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	if addr == "" {
		return false
	}
	for _, a := range p.Allowed {
		if a == addr {
			return true
		}
	}
	return false
}

// Describe renders the allowlist for user-facing output.
func (p SendPolicy) Describe() string {
	if len(p.Allowed) == 0 {
		return fmt.Sprintf("sending is disabled (empty allowlist via %s)", p.Source)
	}
	return fmt.Sprintf("allowlist (%s): %s", p.Source, strings.Join(p.Allowed, ", "))
}

// CheckRecipients returns a single error naming every address that is not
// permitted, so the operator sees the whole problem at once instead of fixing
// one address per attempt.
func (p SendPolicy) CheckRecipients(addrs []string) error {
	if len(addrs) == 0 {
		return fmt.Errorf("no recipients given")
	}
	var denied []string
	for _, a := range addrs {
		if !p.Permits(a) {
			denied = append(denied, a)
		}
	}
	if len(denied) == 0 {
		return nil
	}
	if len(p.Allowed) == 0 {
		return fmt.Errorf("sending is disabled: the allowlist is empty (%s); "+
			"refusing to send to %s", p.Source, strings.Join(denied, ", "))
	}
	return fmt.Errorf("recipient not allowed: %s — this build only sends to %s "+
		"(override with DUXMAIL_SEND_ALLOWLIST)", strings.Join(denied, ", "),
		strings.Join(p.Allowed, ", "))
}
