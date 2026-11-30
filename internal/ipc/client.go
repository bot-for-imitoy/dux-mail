package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"time"
)

// Client speaks the line-delimited JSON protocol to a daemon.
//
// A Client is safe for concurrent use: each Call borrows a connection from the
// pool, so eight goroutines issuing eight requests get eight independent
// connections and cannot interleave responses.
type Client struct {
	socketPath string
	timeout    time.Duration
}

// NewClient returns a client for the given socket path.
func NewClient(socketPath string) *Client {
	return &Client{socketPath: socketPath, timeout: 30 * time.Second}
}

// Error is a structured error returned by the daemon.
type RemoteError struct {
	Code    string
	Message string
	Hint    string
}

func (e *RemoteError) Error() string {
	if e.Hint != "" {
		return fmt.Sprintf("%s (hint: %s)", e.Message, e.Hint)
	}
	return e.Message
}

// ErrDaemonUnavailable reports that no daemon answered. Callers use this to
// fall back to a direct connection.
var ErrDaemonUnavailable = errors.New("dmail daemon is not running")

// Ping checks whether a daemon is alive on the socket.
func (c *Client) Ping() error {
	_, err := c.Call(MethodPing, nil)
	return err
}

// Call sends one request and returns the decoded data payload.
//
// out may be nil; when non-nil it receives the "data" object.
func (c *Client) Call(method string, params any, out ...any) (json.RawMessage, error) {
	req := Request{
		V:      Version,
		ID:     newRequestID(),
		Method: method,
	}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("encode params for %s: %w", method, err)
		}
		req.Params = raw
	}

	conn, err := net.DialTimeout("unix", c.socketPath, c.timeout)
	if err != nil {
		if isNoDaemon(err) {
			return nil, ErrDaemonUnavailable
		}
		return nil, fmt.Errorf("connect to %s: %w", c.socketPath, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(c.timeout))

	line, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}

	br := bufio.NewReaderSize(conn, 64<<10)
	respLine, err := br.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	var resp Response
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if resp.V != Version {
		return nil, fmt.Errorf("daemon speaks protocol v%d, client speaks v%d", resp.V, Version)
	}
	if resp.ID != req.ID {
		return nil, fmt.Errorf("response id %q does not match request id %q", resp.ID, req.ID)
	}
	if !resp.OK {
		if resp.Error == nil {
			return nil, &RemoteError{Code: CodeInternal, Message: "daemon reported failure without a code"}
		}
		return nil, &RemoteError{
			Code:    resp.Error.Code,
			Message: resp.Error.Message,
			Hint:    resp.Error.Hint,
		}
	}

	if len(out) > 0 && out[0] != nil {
		if err := json.Unmarshal(resp.Data, out[0]); err != nil {
			return resp.Data, fmt.Errorf("decode %s payload: %w", method, err)
		}
	}
	return resp.Data, nil
}

// isNoDaemon reports whether a dial error means "nothing is listening".
func isNoDaemon(err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if errors.Is(opErr.Err, os.ErrNotExist) {
			return true
		}
		var syscallErr *os.SyscallError
		if errors.As(opErr.Err, &syscallErr) {
			switch syscallErr.Err.Error() {
			case "connection refused", "no such file or directory", "connect: no such file or directory":
				return true
			}
		}
	}
	msg := err.Error()
	for _, s := range []string{
		"connection refused",
		"no such file or directory",
		"cannot find the file",
	} {
		if contains(msg, s) {
			return true
		}
	}
	return false
}

func contains(haystack, needle string) bool {
	if len(needle) == 0 {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

// reqCounter makes request IDs unique within a process without a mutex race
// being fatal (IDs only need to be unique per connection in practice).
var reqCounter atomic.Uint64

// newRequestID returns a short unique identifier for one call.
func newRequestID() string {
	n := reqCounter.Add(1)
	return fmt.Sprintf("r%d-%d", time.Now().UnixNano()&0xffffff, n)
}

// RawCall sends one pre-encoded request line and returns the raw response
// line. It exists so that protocol-level tests can send malformed or
// wrong-version traffic that the typed helpers would never produce.
func (c *Client) RawCall(requestLine string) ([]byte, error) {
	conn, err := net.DialTimeout("unix", c.socketPath, c.timeout)
	if err != nil {
		if isNoDaemon(err) {
			return nil, ErrDaemonUnavailable
		}
		return nil, fmt.Errorf("connect to %s: %w", c.socketPath, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(c.timeout))

	if _, err := conn.Write([]byte(requestLine + "\n")); err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}
	br := bufio.NewReaderSize(conn, 64<<10)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	return line, nil
}
