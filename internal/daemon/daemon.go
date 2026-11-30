// Package daemon implements the long-running dmail daemon: IMAP sessions,
// the in-memory cache, new-mail polling, and the Unix-socket IPC server.
package daemon

import (
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"duxmail/internal/config"
	"duxmail/internal/mail"
)

// Options configures a daemon instance.
type Options struct {
	// SocketPath overrides the default socket location.
	SocketPath string
	// ConfigPath overrides the default config file.
	ConfigPath string
	// Logger receives lifecycle and downgrade notices.
	Logger *log.Logger
	// PollInterval overrides general.poll_interval.
	PollInterval time.Duration
	// DisablePolling turns off the background new-mail check (used by tests).
	DisablePolling bool
}

// Daemon owns the mail connections and answers IPC requests.
type Daemon struct {
	opts     Options
	log      *log.Logger
	resolver *config.Resolver
	started  time.Time

	mu       sync.Mutex
	sessions map[string]*mail.Client // keyed by account e-mail
	lastErr  map[string]string
	// folderBusy records the in-flight folder mutation per account. IMAP is
	// stateful per connection, so two concurrent RENAMEs on one session would
	// interleave their responses; the daemon serialises them instead.
	folderBusy map[string]string
	// maxAttachment bounds one downloaded attachment; 0 means the default.
	maxAttachment int64
	closed        bool

	stopPoll   chan struct{}
	shutdownCh chan struct{}
	shutdownON bool
}

// New builds a daemon, loading configuration and the credential store.
func New(opts Options) (*Daemon, error) {
	if opts.Logger == nil {
		opts.Logger = log.New(os.Stderr, "dmail: ", log.LstdFlags)
	}
	var (
		res *config.Resolver
		err error
	)
	if opts.ConfigPath != "" {
		res, err = config.NewResolverAt(opts.ConfigPath)
	} else {
		res, err = config.NewResolver()
	}
	if err != nil {
		return nil, err
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = time.Duration(res.Config().General.PollInterval) * time.Second
	}
	return &Daemon{
		opts:       opts,
		log:        opts.Logger,
		resolver:   res,
		started:    time.Now(),
		sessions:   map[string]*mail.Client{},
		lastErr:    map[string]string{},
		folderBusy: map[string]string{},
		stopPoll:   make(chan struct{}),
		shutdownCh: make(chan struct{}),
	}, nil
}

// Resolver exposes the configuration resolver.
func (d *Daemon) Resolver() *config.Resolver { return d.resolver }

// LogStartup writes the banner and, critically, the credential-backend
// notice. A downgraded backend is announced every single start.
func (d *Daemon) LogStartup(socketPath string) {
	d.log.Printf("dux-mail daemon starting (protocol v1)")
	d.log.Printf("config: %s", d.resolver.Path())
	d.log.Printf("socket: %s", socketPath)

	be := d.resolver.Backend()
	if be.Secure() {
		d.log.Printf("credential store: system keyring (Secret Service)")
		return
	}
	// Loud, multi-line, impossible to miss.
	d.log.Printf("WARNING: credential store is NOT the system keyring")
	d.log.Printf("WARNING: %s", be.Warning())
	d.log.Printf("WARNING: %s", be.Reason)
	d.log.Printf("WARNING: run `dmail status` to see this warning at any time")
}

// session returns a connected client for the account, dialing if needed.
func (d *Daemon) session(key string) (*mail.Client, *config.Account, error) {
	acc, err := d.resolver.Resolve(key)
	if err != nil {
		return nil, nil, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.sessions[acc.Email]; ok {
		return c, acc, nil
	}
	c, err := mail.Dial(acc)
	if err != nil {
		d.lastErr[acc.Email] = err.Error()
		return nil, acc, err
	}
	delete(d.lastErr, acc.Email)
	d.sessions[acc.Email] = c
	return c, acc, nil
}

// dropSession closes and forgets a dead connection.
func (d *Daemon) dropSession(email string) {
	d.mu.Lock()
	c := d.sessions[email]
	delete(d.sessions, email)
	d.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

// call runs fn with a session, retrying once on a stale connection.
//
// IMAP servers drop idle connections; a single reconnect makes the daemon
// resilient without hiding real failures.
func (d *Daemon) call(key string, fn func(*mail.Client) error) (*config.Account, error) {
	c, acc, err := d.session(key)
	if err != nil {
		return acc, err
	}
	err = fn(c)
	if err == nil {
		return acc, nil
	}
	if !isConnectionError(err) {
		return acc, err
	}
	d.dropSession(acc.Email)
	c, _, err2 := d.session(acc.Email)
	if err2 != nil {
		return acc, err
	}
	return acc, fn(c)
}

// isConnectionError reports whether an error means the connection is gone.
func isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) {
		return true
	}
	msg := err.Error()
	for _, s := range []string{
		"use of closed network connection",
		"broken pipe",
		"connection reset",
		"EOF",
		"not authenticated",
		"connection closed",
	} {
		if containsFold(msg, s) {
			return true
		}
	}
	return false
}

func containsFold(h, n string) bool {
	return len(n) == 0 || indexFold(h, n) >= 0
}

func indexFold(h, n string) int {
	hl, nl := len(h), len(n)
	for i := 0; i+nl <= hl; i++ {
		if equalFold(h[i:i+nl], n) {
			return i
		}
	}
	return -1
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// Close disconnects every session and stops polling.
func (d *Daemon) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	close(d.stopPoll)
	sessions := make([]*mail.Client, 0, len(d.sessions))
	for _, c := range d.sessions {
		sessions = append(sessions, c)
	}
	d.sessions = map[string]*mail.Client{}
	d.mu.Unlock()

	for _, c := range sessions {
		_ = c.Close()
	}
	return nil
}

// Shutdown asks the serving loop to exit gracefully.
func (d *Daemon) RequestShutdown() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shutdownON {
		return
	}
	d.shutdownON = true
	close(d.shutdownCh)
}

// ShutdownRequested returns a channel closed when a client asks the daemon to
// stop.
func (d *Daemon) ShutdownRequested() <-chan struct{} { return d.shutdownCh }

// Uptime returns how long the daemon has been running.
func (d *Daemon) Uptime() time.Duration { return time.Since(d.started) }

// StartPolling checks INBOX periodically and logs new arrivals.
//
// It never blocks: the loop lives in its own goroutine and exits on Close.
func (d *Daemon) StartPolling() {
	if d.opts.DisablePolling || d.opts.PollInterval <= 0 {
		return
	}
	go d.pollLoop(d.opts.PollInterval)
}

func (d *Daemon) pollLoop(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	// seen tracks the highest UID announced per account, so only genuinely new
	// mail is logged once.
	seen := map[string]uint32{}
	for {
		select {
		case <-d.stopPoll:
			return
		case <-t.C:
		}
		d.mu.Lock()
		emails := make([]string, 0, len(d.sessions))
		for e := range d.sessions {
			emails = append(emails, e)
		}
		d.mu.Unlock()

		for _, email := range emails {
			d.pollAccount(email, seen)
		}
	}
}

func (d *Daemon) pollAccount(email string, seen map[string]uint32) {
	_, err := d.call(email, func(c *mail.Client) error {
		res, err := c.List(mail.ListOptions{Mailbox: "INBOX", Limit: 1})
		if err != nil {
			return err
		}
		if len(res.Messages) == 0 {
			return nil
		}
		top := res.Messages[0]
		if prev, ok := seen[email]; ok && top.UID > prev {
			d.log.Printf("new mail for %s: uid %d", config.RedactEmail(email), top.UID)
		}
		seen[email] = top.UID
		return nil
	})
	if err != nil {
		if isConnectionError(err) {
			return
		}
		d.log.Printf("poll %s failed: %v", config.RedactEmail(email), err)
	}
}

// ErrNoSocket is returned when the socket path cannot be derived.
var ErrNoSocket = errors.New("cannot determine the daemon socket path")

// SocketPath resolves the socket path for the current process.
func SocketPath(opts Options) (string, error) {
	if opts.SocketPath != "" {
		return opts.SocketPath, nil
	}
	p, err := defaultSocketPath()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoSocket, err)
	}
	return p, nil
}
