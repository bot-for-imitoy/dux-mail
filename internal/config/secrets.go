package config

import (
	"strings"
)

// RedactEmail masks the local part of an e-mail address for logs: "bot@x" ->
// "b***@x". Never prints a full address together with credentials.
func RedactEmail(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at <= 0 {
		if len(addr) <= 2 {
			return "***"
		}
		return addr[:1] + "***"
	}
	local, domain := addr[:at], addr[at:]
	if len(local) <= 1 {
		return "*" + domain
	}
	return local[:1] + "***" + domain
}

// RedactSecret masks a secret, keeping only its length so that operators can
// tell "empty" from "wrong password" without leaking the value.
func RedactSecret(s string) string {
	if s == "" {
		return "<empty>"
	}
	return strings.Repeat("*", 8) + "(" + itoa(len(s)) + " chars)"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// MaskSecrets replaces any occurrence of the given secrets in text with
// "<redacted>". Used before writing errors to logs or stdout.
func MaskSecrets(text string, secrets ...string) string {
	for _, s := range secrets {
		if len(s) >= 4 {
			text = strings.ReplaceAll(text, s, "<redacted>")
		}
	}
	return text
}
