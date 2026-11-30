package ipc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MaxLineBytes caps a single request line. Requests are small: a list request
// naming a mailbox is a few hundred bytes. The cap protects the daemon from a
// runaway client without limiting legitimate use.
const MaxLineBytes = 1 << 20 // 1 MiB

// Handler executes one method. Returning an *Error yields a structured error
// response; returning any other error yields CodeInternal.
type Handler func(req *Request) (any, *Error)

// EventEmitter publishes one event to the calling client.
//
// It is only valid during the call that supplied it: emitting after the call
// returns is a programming error and the write is dropped. It never blocks on
// an unsubscribed event, so a handler cannot tell whether anyone is listening.
type EventEmitter func(event string, data any)

// StreamingHandler is a Handler that may emit events while it runs.
//
// Long-running methods (an attachment download, a draft save that replaces an
// older draft) use this to report progress. A client that did not subscribe
// still receives its response; the events are simply not sent.
type StreamingHandler func(req *Request, emit EventEmitter) (any, *Error)

// Server is the daemon side of the socket protocol.
type Server struct {
	// SocketPath is the listening socket.
	SocketPath string
	// Log receives lifecycle messages. Never log request params wholesale:
	// they can name accounts.
	Log *log.Logger
	// Handle dispatches a validated request.
	Handle Handler
	// HandleStream, when set, takes precedence over Handle for methods that
	// may emit events. Requests handled here still get exactly one response.
	HandleStream StreamingHandler
	// MaxConns bounds concurrent client connections. Default 64.
	MaxConns int64

	ln     net.Listener
	wg     sync.WaitGroup
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	sem    chan struct{}
}

// SocketPathFor returns $XDG_RUNTIME_DIR/dux-mail/sock, falling back to
// $TMPDIR/dux-mail-<uid>/sock when XDG_RUNTIME_DIR is unset.
func SocketPathFor() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("dux-mail-%d", os.Getuid()))
	}
	return filepath.Join(dir, "dux-mail", "sock"), nil
}

// Listen creates the listening socket, replacing a stale one.
//
// A stale socket from a crashed daemon is removed only after confirming that
// nothing answers on it, so a running daemon is never silently displaced.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create socket directory: %w", err)
	}
	if c, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
		c.Close()
		return nil, fmt.Errorf("another dmail daemon is already listening on %s", path)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("chmod socket: %w", err)
	}
	return ln, nil
}

// Serve accepts connections until Close is called.
func (s *Server) Serve(ln net.Listener) error {
	if s.MaxConns <= 0 {
		s.MaxConns = 64
	}
	// Registration must be atomic with respect to Close: a Close that lands
	// before Serve would otherwise leave the listener open forever.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	s.ln = ln
	if s.conns == nil {
		s.conns = make(map[net.Conn]struct{})
	}
	s.mu.Unlock()

	s.SocketPath = ln.Addr().String()
	s.sem = make(chan struct{}, s.MaxConns)
	if s.Log == nil {
		s.Log = log.New(io.Discard, "", 0)
	}

	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			return err
		}
		select {
		case s.sem <- struct{}{}:
		default:
			// Too many clients: refuse loudly rather than blocking the loop.
			s.Log.Printf("ipc: refusing connection: %d concurrent clients", s.MaxConns)
			_, _ = conn.Write([]byte(`{"v":1,"ok":false,"error":{"code":"internal_error","message":"too many concurrent clients"}}` + "\n"))
			conn.Close()
			continue
		}
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer func() { <-s.sem }()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
			}()
			s.serveConn(c)
		}(conn)
	}
}

// serveConn handles requests on one connection until EOF.
func (s *Server) serveConn(conn net.Conn) {
	defer conn.Close()

	// Idle clients are dropped after this long; a live CLI is much faster.
	_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))

	r := bufio.NewReaderSize(conn, 64<<10)
	w := bufio.NewWriter(conn)

	for {
		line, err := readLine(r)
		if err != nil {
			// A read failure during shutdown is expected: Close() closes the
			// connections to unblock readers.
			if err != io.EOF && !s.isClosing() {
				s.Log.Printf("ipc: read error: %v", err)
			}
			return
		}
		if len(line) == 0 {
			continue
		}

		emit := s.eventEmitter(w, conn)
		resp := s.dispatch(line, emit)
		resp.V = Version

		data, err := json.Marshal(resp)
		if err != nil {
			s.Log.Printf("ipc: marshal response: %v", err)
			return
		}
		if _, err := w.Write(append(data, '\n')); err != nil {
			return
		}
		if err := w.Flush(); err != nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
	}
}

// eventEmitter builds an EventEmitter that writes one event line per call.
//
// The client's subscription is enforced by dispatch, not here: this function
// only knows how to put bytes on the wire.
func (s *Server) eventEmitter(w *bufio.Writer, conn net.Conn) EventEmitter {
	var mu sync.Mutex
	return func(event string, data any) {
		mu.Lock()
		defer mu.Unlock()

		ev := Event{V: Version, Event: event}
		if data != nil {
			raw, err := json.Marshal(data)
			if err != nil {
				s.Log.Printf("ipc: marshal event %s: %v", event, err)
				return
			}
			ev.Data = raw
		}
		line, err := json.Marshal(ev)
		if err != nil {
			s.Log.Printf("ipc: marshal event %s: %v", event, err)
			return
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return
		}
		_ = w.Flush()
		// A download can run for minutes; keep the connection alive while it
		// streams.
		_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
	}
}

// subscribed reports whether the request asked for the given event.
func subscribed(req *Request, event string) bool {
	for _, name := range req.Subscribe {
		if name == event || name == "*" {
			return true
		}
	}
	return false
}

// isClosing reports whether Close has begun.
func (s *Server) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// readLine reads one newline-terminated line, rejecting oversized input.
func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > MaxLineBytes {
			return nil, fmt.Errorf("request exceeds %d bytes", MaxLineBytes)
		}
		buf = append(buf, chunk...)
		if err == nil {
			return trimEOL(buf), nil
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF && len(trimEOL(buf)) > 0 {
			return trimEOL(buf), nil
		}
		return nil, err
	}
}

func trimEOL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// dispatch validates and executes one request line, never panicking out.
//
// emit is handed to streaming handlers; it silently discards events the client
// did not subscribe to, so a handler never needs to know what the client wants.
func (s *Server) dispatch(line []byte, emit EventEmitter) (resp Response) {
	defer func() {
		if rec := recover(); rec != nil {
			s.Log.Printf("ipc: panic while handling request: %v", rec)
			resp = Response{OK: false, Error: &Error{
				Code:    CodeInternal,
				Message: "internal error while handling the request",
			}}
		}
	}()

	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		resp.OK = false
		resp.Error = &Error{
			Code:    CodeBadRequest,
			Message: "request is not a valid JSON object",
			Hint:    "send one JSON object per line, terminated by a newline",
		}
		return resp
	}
	// Echo the caller's id first so every response, including errors, is
	// correlatable.
	resp.ID = req.ID

	if vErr := validateVersion(req.V); vErr != nil {
		resp.OK = false
		resp.Error = vErr
		return resp
	}
	if req.Method == "" {
		resp.OK = false
		resp.Error = &Error{Code: CodeBadRequest, Message: "missing \"method\""}
		return resp
	}
	if s.Handle == nil && s.HandleStream == nil {
		resp.OK = false
		resp.Error = &Error{Code: CodeInternal, Message: "no handler installed"}
		return resp
	}

	// Gate the emitter on the request's own subscription list, so a handler
	// can emit unconditionally and a client that never subscribed sees no
	// extra lines.
	out := emit
	if out == nil {
		out = func(string, any) {}
	}
	send := EventEmitter(func(event string, data any) {
		if subscribed(&req, event) {
			out(event, data)
		}
	})

	var (
		data any
		hErr *Error
	)
	// HandleStream takes precedence when installed; its implementation is
	// expected to delegate every non-streaming method back to Handle.
	if s.HandleStream != nil {
		data, hErr = s.HandleStream(&req, send)
	} else {
		data, hErr = s.Handle(&req)
	}
	if hErr != nil {
		resp.OK = false
		resp.Error = hErr
		return resp
	}
	if data == nil {
		resp.OK = true
		return resp
	}
	raw, err := json.Marshal(data)
	if err != nil {
		s.Log.Printf("ipc: marshal payload for %s: %v", req.Method, err)
		resp.OK = false
		resp.Error = &Error{
			Code:    CodeInternal,
			Message: "could not encode the response payload",
		}
		return resp
	}
	resp.OK = true
	resp.Data = raw
	return resp
}

// Close stops accepting and closes live connections.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.ln
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
	if s.SocketPath != "" {
		_ = os.Remove(s.SocketPath)
	}
	return nil
}
