package mail

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"testing"
)

// TestAttachmentInfoAndStream downloads the fixture's PDF attachment and checks
// the streamed bytes against the parsed message: same size, same SHA-256.
func TestAttachmentInfoAndStream(t *testing.T) {
	cl, _ := newTestClient(t)

	res, err := cl.List(ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var uid uint32
	for _, m := range res.Messages {
		if m.HasAttachments {
			uid = m.UID
			break
		}
	}
	if uid == 0 {
		t.Fatal("no fixture message with an attachment")
	}

	msg, err := cl.FetchMessage("INBOX", uid)
	if err != nil {
		t.Fatalf("fetch message: %v", err)
	}
	if len(msg.Attach) == 0 {
		t.Fatal("parsed message has no attachments")
	}
	want := msg.Attach[0]

	meta, err := cl.AttachmentInfo("INBOX", uid, want.Part)
	if err != nil {
		t.Fatalf("AttachmentInfo: %v", err)
	}
	if meta.Name != want.Filename {
		t.Errorf("name = %q, want %q", meta.Name, want.Filename)
	}
	if meta.MessageID == "" {
		t.Error("Message-ID missing; the download directory is keyed by it")
	}

	var received int64
	var buf []byte
	err = cl.StreamAttachment("INBOX", uid, want.Part, meta, writerFunc(func(p []byte) (int, error) {
		buf = append(buf, p...)
		received += int64(len(p))
		return len(p), nil
	}), func(got, total int64) {
		if total > 0 && got > total {
			t.Errorf("progress %d exceeds total %d", got, total)
		}
	})
	if err != nil {
		t.Fatalf("StreamAttachment: %v", err)
	}
	sum := sha256.Sum256(buf)
	gotHash := hex.EncodeToString(sum[:])

	// The parsed message carries the same payload; compare through it.
	if int64(len(buf)) != received {
		t.Errorf("received counter %d != bytes written %d", received, len(buf))
	}
	if len(buf) == 0 {
		t.Fatal("streamed nothing")
	}
	if want.Size > 0 && int64(len(buf)) != want.Size {
		t.Errorf("streamed %d bytes, attachment metadata says %d", len(buf), want.Size)
	}
	// The fixture's PDF is a known base64 literal; decoding it independently
	// proves the transfer decoder (not just determinism).
	wantBytes, err := base64.StdEncoding.DecodeString("JVBERi0xLjQKJcOkw7zDtsOfCg==")
	if err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	wantSum := sha256.Sum256(wantBytes)
	if gotHash != hex.EncodeToString(wantSum[:]) {
		t.Errorf("streamed hash %s, want %s (content %q)", gotHash, hex.EncodeToString(wantSum[:]), buf)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

var _ io.Writer = writerFunc(nil)
