package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// startTestServer runs a server with the given handler on a temp socket.
func startTestServer(t *testing.T, h Handler) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &Server{SocketPath: path, Handle: h}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})
	return srv, path
}

func echoHandler(req *Request) (any, *Error) {
	switch req.Method {
	case "ping":
		return PingData{Pong: true, Version: Version}, nil
	case "echo":
		var p struct {
			Value string `json:"value"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &p)
		}
		return map[string]string{"value": p.Value}, nil
	case "boom":
		return nil, &Error{Code: CodeUpstream, Message: "upstream failed", Hint: "try later"}
	default:
		return nil, &Error{Code: CodeUnknownMethod, Message: "unknown method " + req.Method}
	}
}

func TestPingAndEcho(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	c := NewClient(path)

	if err := c.Ping(); err != nil {
		t.Fatalf("ping: %v", err)
	}

	var out struct {
		Value string `json:"value"`
	}
	if _, err := c.Call("echo", map[string]string{"value": "hello"}, &out); err != nil {
		t.Fatalf("echo: %v", err)
	}
	if out.Value != "hello" {
		t.Errorf("echo = %q, want hello", out.Value)
	}
}

func TestUnknownMethodIsStructured(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	c := NewClient(path)

	_, err := c.Call("nope", nil)
	var remote *RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected *RemoteError, got %T: %v", err, err)
	}
	if remote.Code != CodeUnknownMethod {
		t.Errorf("code = %q, want %q", remote.Code, CodeUnknownMethod)
	}
	// The connection must survive a protocol-level error.
	if err := c.Ping(); err != nil {
		t.Fatalf("connection unusable after an unknown method: %v", err)
	}
}

func TestStructuredErrorCarriesHint(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	c := NewClient(path)

	_, err := c.Call("boom", nil)
	var remote *RemoteError
	if !errors.As(err, &remote) {
		t.Fatalf("expected *RemoteError, got %v", err)
	}
	if remote.Code != CodeUpstream || remote.Hint != "try later" {
		t.Errorf("remote error = %+v", remote)
	}
	if !strings.Contains(err.Error(), "try later") {
		t.Errorf("error string should carry the hint: %q", err.Error())
	}
}

func TestVersionMismatch(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	c := NewClient(path)

	for _, line := range []string{
		`{"v":99,"method":"ping"}`,
		`{"method":"ping"}`,
		`{"v":0,"method":"ping"}`,
	} {
		raw, err := c.RawCall(line)
		if err != nil {
			t.Fatalf("raw call %s: %v", line, err)
		}
		var resp Response
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		if resp.V != Version {
			t.Errorf("response v = %d, want %d", resp.V, Version)
		}
		if resp.OK {
			t.Errorf("request %s should have been rejected", line)
		}
		if resp.Error == nil || resp.Error.Code != CodeVersionMismatch {
			t.Errorf("request %s: error = %+v, want %s", line, resp.Error, CodeVersionMismatch)
		}
	}
}

func TestMalformedJSONIsStructured(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	c := NewClient(path)

	raw, err := c.RawCall(`this is not json`)
	if err != nil {
		t.Fatalf("raw call: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.OK || resp.Error == nil || resp.Error.Code != CodeBadRequest {
		t.Errorf("malformed request response = %+v", resp)
	}
	// Still usable.
	if err := c.Ping(); err != nil {
		t.Errorf("connection died after malformed input: %v", err)
	}
}

func TestRequestIDIsEchoed(t *testing.T) {
	_, path := startTestServer(t, echoHandler)

	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	for _, id := range []string{"abc", "r1-2", "with space"} {
		payload, _ := json.Marshal(Request{V: Version, ID: id, Method: "ping"})
		if _, err := conn.Write(append(payload, '\n')); err != nil {
			t.Fatalf("write: %v", err)
		}
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var resp Response
		if err := json.Unmarshal(line, &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.ID != id {
			t.Errorf("response id = %q, want %q", resp.ID, id)
		}
	}
}

func TestConcurrentClientsDoNotCrosstalk(t *testing.T) {
	_, path := startTestServer(t, func(req *Request) (any, *Error) {
		var p struct {
			Value string `json:"value"`
		}
		_ = json.Unmarshal(req.Params, &p)
		// Variable delay to maximise the chance of interleaving.
		if len(p.Value)%3 == 0 {
			time.Sleep(2 * time.Millisecond)
		}
		return map[string]string{"value": p.Value}, nil
	})

	const workers = 8
	c := NewClient(path)
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			want := strings.Repeat("x", i+1)
			for j := 0; j < 5; j++ {
				var out struct {
					Value string `json:"value"`
				}
				if _, err := c.Call("echo", map[string]string{"value": want}, &out); err != nil {
					errs <- err
					return
				}
				if out.Value != want {
					errs <- errors.New("crosstalk: worker " + want + " got " + out.Value)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatal(err)
	}
}

func TestClientWithoutDaemon(t *testing.T) {
	c := NewClient(filepath.Join(t.TempDir(), "nope.sock"))
	err := c.Ping()
	if !errors.Is(err, ErrDaemonUnavailable) {
		t.Errorf("expected ErrDaemonUnavailable, got %v", err)
	}
}

func TestListenRefusesSecondDaemon(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	// A stale-but-live socket must not be taken over.
	if _, err := Listen(path); err == nil {
		t.Fatal("Listen should refuse while another daemon is answering")
	}
}

func TestListenReplacesStaleSocket(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sock")

	// Create a socket file with nothing listening on it.
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ln.Close()

	ln2, err := Listen(path)
	if err != nil {
		t.Fatalf("Listen should replace a stale socket: %v", err)
	}
	ln2.Close()
}

func TestOversizedRequestDoesNotCrashServer(t *testing.T) {
	srv, path := startTestServer(t, echoHandler)

	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// A single line larger than MaxLineBytes must be refused; the server keeps
	// running for other clients.
	huge := strings.Repeat("a", MaxLineBytes+10)
	_, _ = conn.Write([]byte(huge + "\n"))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _ = bufio.NewReader(conn).ReadBytes('\n')

	if err := NewClient(path).Ping(); err != nil {
		t.Fatalf("server died after an oversized request: %v", err)
	}
	_ = srv
}

func TestParamsDecodingErrorIsStructured(t *testing.T) {
	_, path := startTestServer(t, echoHandler)
	c := NewClient(path)

	// "params" is not an object; the handler ignores it, so this must succeed
	// rather than crash.
	raw, err := c.RawCall(`{"v":1,"method":"echo","params":"not-an-object"}`)
	if err != nil {
		t.Fatalf("raw call: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.OK {
		t.Errorf("scalar params should still reach the handler: %+v", resp)
	}
}
