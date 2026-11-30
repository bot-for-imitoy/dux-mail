// Package attach writes downloaded attachments safely.
//
// Every rule here exists because an attachment name comes from a remote
// server: it is hostile input. The package therefore never trusts a name, never
// writes outside the requested directory, never follows a symlink, and never
// leaves a half-written file behind as if it were complete.
package attach

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// DefaultMaxBytes bounds one attachment (50 MiB).
const DefaultMaxBytes int64 = 50 << 20

// MaxNameBytes bounds the sanitised file name.
const MaxNameBytes = 200

var (
	// ErrTooLarge means the stream exceeded the byte limit.
	ErrTooLarge = errors.New("attachment exceeds the size limit")
	// ErrUnsafePath means the resolved path would leave the destination.
	ErrUnsafePath = errors.New("attachment path escapes the destination directory")
	// ErrNoName means a usable name could not be derived.
	ErrNoName = errors.New("attachment has no usable file name")
)

// SanitizeName turns a remote file name into a single safe path component.
//
// It applies NFKC first (so lookalike characters normalise), then replaces path
// separators, NUL and control characters, collapses "..", trims dots and
// spaces, and truncates on a rune boundary to 200 bytes. A name that cannot be
// salvaged becomes "attachment-<index>" plus the original extension.
func SanitizeName(raw string, index int) string {
	name := norm.NFKC.String(raw)
	name = strings.TrimSpace(name)

	// Leading traversal and separators are meaningless: drop them before the
	// character whitelist, so "../../x" becomes "x" rather than "____x".
	for {
		trimmed := false
		for _, prefix := range []string{"../", `..\`, "./", `.\`} {
			if strings.HasPrefix(name, prefix) {
				name = name[len(prefix):]
				trimmed = true
			}
		}
		if !trimmed {
			break
		}
	}
	name = strings.TrimLeft(name, `/\`)
	name = strings.TrimLeft(name, ". ")

	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f, r == '/', r == '\\', r == ':', r == 0:
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	name = b.String()

	// ".." anywhere is suspicious; a single "." is meaningless.
	name = strings.ReplaceAll(name, "..", "_")
	name = strings.Trim(name, " .")
	name = strings.TrimSpace(name)

	if name == "" || name == "." {
		if ext := safeExt(raw); ext != "" {
			return fmt.Sprintf("attachment-%d%s", index, ext)
		}
		return fmt.Sprintf("attachment-%d", index)
	}

	if len(name) > MaxNameBytes {
		ext := safeExt(name)
		if len(ext) >= MaxNameBytes-8 {
			ext = ""
		}
		keep := MaxNameBytes - len(ext)
		cut := 0
		for i := range name {
			if i > keep {
				break
			}
			cut = i
		}
		// Back off to the last rune boundary at or below keep.
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = strings.TrimRight(name[:cut], " .")
		if name == "" {
			name = fmt.Sprintf("attachment-%d", index)
		}
		name += ext
	}
	return name
}

// safeExt returns a conservative extension (".pdf") from a raw name.
func safeExt(raw string) string {
	i := strings.LastIndex(raw, ".")
	if i < 0 || i == len(raw)-1 {
		return ""
	}
	ext := strings.TrimSpace(raw[i:])
	if len(ext) < 2 || len(ext) > 12 {
		return ""
	}
	for _, r := range ext[1:] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return ""
		}
	}
	return ext
}

// MessageHash derives the per-message directory name.
//
// The Message-ID is preferred because it survives UID renumbering; an empty id
// falls back to a fixed bucket rather than leaking the UID into a path.
func MessageHash(messageID string) string {
	id := strings.TrimSpace(messageID)
	if id == "" {
		id = "no-message-id"
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

// Dir creates and returns <destDir>/<message hash>, both 0700, and refuses to
// hand back a directory that resolves outside destDir (symlinked destination).
func Dir(destDir, messageID string) (string, error) {
	if strings.TrimSpace(destDir) == "" {
		return "", fmt.Errorf("attachment: destination directory is required")
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return "", fmt.Errorf("attachment: resolve destination: %w", err)
	}
	if err := os.MkdirAll(absDest, 0o700); err != nil {
		return "", fmt.Errorf("attachment: create destination: %w", err)
	}
	dir := filepath.Join(absDest, MessageHash(messageID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("attachment: create message directory: %w", err)
	}

	realDest, err := filepath.EvalSymlinks(absDest)
	if err != nil {
		return "", fmt.Errorf("attachment: resolve destination links: %w", err)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("attachment: resolve message directory links: %w", err)
	}
	if !within(realDest, realDir) {
		return "", ErrUnsafePath
	}
	return dir, nil
}

// Target validates the path a download would take, without touching the disk.
// Dry runs use this so a preview never creates directories.
func Target(destDir, messageID, name string) (string, error) {
	if strings.TrimSpace(destDir) == "" {
		return "", fmt.Errorf("attachment: destination directory is required")
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return "", fmt.Errorf("attachment: resolve destination: %w", err)
	}
	dir := filepath.Join(absDest, MessageHash(messageID))
	if strings.ContainsRune(name, os.PathSeparator) || strings.ContainsAny(name, `/\`) {
		return "", ErrUnsafePath
	}
	final := filepath.Clean(filepath.Join(dir, name))
	if !within(absDest, final) || filepath.Dir(final) != dir {
		return "", ErrUnsafePath
	}
	return final, nil
}

// ResolvePath builds and validates the final path for one attachment, creating
// the per-message directory.
func ResolvePath(destDir, messageID, name string) (string, error) {
	if _, err := Target(destDir, messageID, name); err != nil {
		return "", err
	}
	dir, err := Dir(destDir, messageID)
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(name, os.PathSeparator) || strings.ContainsAny(name, `/\`) {
		return "", ErrUnsafePath
	}
	final := filepath.Clean(filepath.Join(dir, name))
	if filepath.Dir(final) != dir || !within(dir, final) {
		return "", ErrUnsafePath
	}
	return final, nil
}

// within reports whether child is inside parent (not equal).
func within(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if parent == child {
		return true
	}
	return strings.HasPrefix(child, parent+string(os.PathSeparator))
}

// Result describes a completed download.
type Result struct {
	Path   string
	Name   string
	Size   int64
	SHA256 string
}

// Writer streams one attachment to a temporary file and publishes it with an
// atomic rename. A partially written download is never visible under the final
// name, and an existing file is never overwritten.
type Writer struct {
	dir       string
	finalPath string
	tempPath  string
	temp      *os.File
	hasher    hash.Hash
	max       int64
	written   int64
	aborted   bool
	done      bool
	mu        sync.Mutex
}

// Create reserves a unique final name and opens a temporary file beside it.
//
// Names are claimed with O_CREAT|O_EXCL|O_NOFOLLOW, so an existing file, a
// dangling symlink and a symlink to another file are all "taken" rather than
// followed: the download gets "-1", "-2", … instead of destroying anything.
func Create(destDir, messageID, rawName string, max int64) (*Writer, error) {
	if max <= 0 {
		max = DefaultMaxBytes
	}
	dir, err := Dir(destDir, messageID)
	if err != nil {
		return nil, err
	}
	base := SanitizeName(rawName, 1)

	for i := 0; i < 1000; i++ {
		name := base
		if i > 0 {
			name = withSuffix(base, i)
		}
		final := filepath.Join(dir, name)
		f, err := os.OpenFile(final, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrExist) || errors.Is(err, syscall.ELOOP) {
				continue
			}
			return nil, fmt.Errorf("attachment: claim %q: %w", name, err)
		}
		_ = f.Close()

		tmp, err := os.OpenFile(filepath.Join(dir, "."+name+".part"), os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			_ = os.Remove(final)
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return nil, fmt.Errorf("attachment: create temporary file: %w", err)
		}
		return &Writer{
			dir:       dir,
			finalPath: final,
			tempPath:  tmp.Name(),
			temp:      tmp,
			hasher:    sha256.New(),
			max:       max,
		}, nil
	}
	return nil, fmt.Errorf("attachment: no free name for %q", base)
}

// withSuffix inserts "-n" before the extension, keeping the whole name within
// MaxNameBytes: a truncated 200-byte name plus "-1" must not exceed the cap.
func withSuffix(name string, n int) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	suffix := fmt.Sprintf("-%d", n)
	budget := MaxNameBytes - len(ext) - len(suffix)
	if budget < 8 {
		base = "attachment"
		budget = len(base)
	}
	if len(base) > budget {
		cut := 0
		for i := range base {
			if i > budget {
				break
			}
			cut = i
		}
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		base = strings.TrimRight(base[:cut], " .")
	}
	if base == "" {
		base = "attachment"
	}
	return base + suffix + ext
}

// Write streams bytes, enforcing the size limit.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.aborted || w.done {
		return 0, fmt.Errorf("attachment: writer is closed")
	}
	if w.written+int64(len(p)) > w.max {
		return 0, ErrTooLarge
	}
	n, err := w.temp.Write(p)
	if n > 0 {
		w.hasher.Write(p[:n])
		w.written += int64(n)
	}
	return n, err
}

// Written reports how many bytes have been accepted so far.
func (w *Writer) Written() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.written
}

// Commit flushes the temporary file and atomically publishes it.
func (w *Writer) Commit() (Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.aborted || w.done {
		return Result{}, fmt.Errorf("attachment: writer is closed")
	}
	if err := w.temp.Sync(); err != nil {
		w.cleanupLocked()
		return Result{}, fmt.Errorf("attachment: sync: %w", err)
	}
	if err := w.temp.Close(); err != nil {
		w.cleanupLocked()
		return Result{}, fmt.Errorf("attachment: close: %w", err)
	}
	if err := os.Rename(w.tempPath, w.finalPath); err != nil {
		w.cleanupLocked()
		return Result{}, fmt.Errorf("attachment: publish: %w", err)
	}
	w.done = true
	return Result{
		Path:   w.finalPath,
		Name:   filepath.Base(w.finalPath),
		Size:   w.written,
		SHA256: hex.EncodeToString(w.hasher.Sum(nil)),
	}, nil
}

// Abort removes the temporary file and the reserved name.
func (w *Writer) Abort() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cleanupLocked()
}

// cleanupLocked removes every artefact of an unfinished download.
func (w *Writer) cleanupLocked() {
	if w.done || w.aborted {
		return
	}
	w.aborted = true
	if w.temp != nil {
		_ = w.temp.Close()
	}
	_ = os.Remove(w.tempPath)
	_ = os.Remove(w.finalPath)
}

// Path returns the final path this writer will publish to.
func (w *Writer) Path() string { return w.finalPath }
