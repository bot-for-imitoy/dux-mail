// Package mail implements the IMAP/SMTP transport and MIME handling for
// dux-mail.
package mail

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"duxmail/internal/config"
	"duxmail/internal/version"
)

// Client is a connected IMAP session bound to one account.
type Client struct {
	account *config.Account
	c       *imapclient.Client
}

// Dial opens an IMAP connection and authenticates with LOGIN.
//
// The account must already have IMAPHost/IMAPPort/IMAPTLS and credentials set.
func Dial(acc *config.Account) (*Client, error) {
	var c *imapclient.Client
	var err error

	host, _, splitErr := net.SplitHostPort(acc.IMAPAddr())
	if splitErr != nil {
		host = acc.IMAPHost
	}

	opts := &imapclient.Options{
		TLSConfig: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
		Dialer:    &net.Dialer{Timeout: 20 * time.Second},
	}
	if config.TLSInsecure() {
		// Opt-in escape hatch for self-signed local test servers.
		opts.TLSConfig.InsecureSkipVerify = true
	}

	switch acc.IMAPSecurity {
	case config.SecurityNone:
		// Plaintext IMAP is only for local test servers; never used for the
		// default (SSL) or STARTTLS configurations.
		c, err = imapclient.DialInsecure(acc.IMAPAddr(), opts)
	case config.SecurityStartTLS:
		c, err = imapclient.DialStartTLS(acc.IMAPAddr(), opts)
	default:
		c, err = imapclient.DialTLS(acc.IMAPAddr(), opts)
	}
	if err != nil {
		return nil, fmt.Errorf("imap dial %s: %w", acc.IMAPAddr(), err)
	}

	cl := &Client{account: acc, c: c}
	if err := cl.login(); err != nil {
		_ = c.Close()
		return nil, err
	}
	return cl, nil
}

func (cl *Client) login() error {
	if err := cl.c.Login(cl.account.Username(), cl.account.Password).Wait(); err != nil {
		base := fmt.Errorf("imap login as %s: %w", config.RedactEmail(cl.account.Username()),
			maskErr(err, cl.account.Password))
		return wrapAuthError(base, cl.account.Password)
	}
	// Some providers are happier when the client identifies itself (RFC 2971).
	if caps := cl.c.Caps(); caps.Has(imap.CapID) {
		id := &imap.IDData{Name: "dux-mail", Version: version.Version, Vendor: "duxlabs"}
		_, _ = cl.c.ID(id).Wait()
	}
	return nil
}

// Close logs out and releases the connection.
func (cl *Client) Close() error {
	if cl.c == nil {
		return nil
	}
	_ = cl.c.Logout().Wait()
	return cl.c.Close()
}

// Address returns the IMAP endpoint this client is connected to.
func (cl *Client) Address() string { return cl.account.IMAPAddr() }

// Capabilities returns the server capability set.
func (cl *Client) Capabilities() imap.CapSet { return cl.c.Caps() }

// Select selects a mailbox and returns its status.
func (cl *Client) Select(mailbox string) (*imap.SelectData, error) {
	data, err := cl.c.Select(mailbox, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("imap select %q: %w", mailbox, maskErr(err, cl.account.Password))
	}
	return data, nil
}

// ListMailboxes returns all mailboxes matching pattern ("" means "*").
func (cl *Client) ListMailboxes(pattern string) ([]*imap.ListData, error) {
	if pattern == "" {
		pattern = "*"
	}
	list, err := cl.c.List("", pattern, nil).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap list %q: %w", pattern, maskErr(err, cl.account.Password))
	}
	return list, nil
}

// maskErr redacts a secret from an error while preserving the error type, so
// that callers can still inspect e.g. *imap.Error.
func maskErr(err error, secret string) error {
	if err == nil {
		return nil
	}
	if secret != "" && strings.Contains(err.Error(), secret) {
		return fmt.Errorf("%s", config.MaskSecrets(err.Error(), secret))
	}
	return err
}

// AuthHint is the operator-facing advice appended to authentication failures.
// It is deliberately non-destructive: no retry, no credential probing.
const AuthHint = `hint: the server refused the credentials. For Alibaba enterprise mail this
usually means (a) IMAP/SMTP is not enabled in the webmail settings, or (b) a
client-specific password (客户端安全密码/授权码) has not been created for this
client. Verify both in the Alibaba webmail UI before retrying; do not retry
the same password repeatedly, as the account may be locked.`

// wrapAuthError attaches the provider hint to authentication failures.
func wrapAuthError(err error, password string) error {
	if err == nil {
		return nil
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) && imapErr.Type == imap.StatusResponseTypeNo {
		return fmt.Errorf("%w\n\n%s", err, AuthHint)
	}
	return err
}
