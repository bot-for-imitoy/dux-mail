package attach

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSanitizeNameTable(t *testing.T) {
	cases := []struct {
		raw   string
		want  string
		exact bool
	}{
		{raw: "../../x", want: "x"},
		{raw: "/etc/passwd", want: "etc_passwd"},
		{raw: "a/../../b", want: "a_____b"},
		{raw: "..", want: "attachment-1"},
		{raw: ".", want: "attachment-1"},
		{raw: "", want: "attachment-1"},
		{raw: "   ", want: "attachment-1"},
		{raw: "C:\\temp\\evil.exe", want: "C__temp_evil.exe"},
		{raw: "a\x00b.txt", want: "a_b.txt"},
		{raw: "bell\x07name.txt", want: "bell_name.txt"},
		{raw: "  report.pdf  ", want: "report.pdf"},
		{raw: "草稿：报告.pdf", want: "草稿_报告.pdf"},
		{raw: "😀 emoji.txt", want: "😀 emoji.txt"},
		{raw: ".hidden", want: "hidden"},
	}
	for _, c := range cases {
		got := SanitizeName(c.raw, 1)
		if got != c.want {
			t.Errorf("SanitizeName(%q) = %q, want %q", c.raw, got, c.want)
		}
		if strings.ContainsAny(got, `/\`) || strings.Contains(got, "..") {
			t.Errorf("SanitizeName(%q) = %q still contains a separator or ..", c.raw, got)
		}
		if got == "." || got == ".." || got == "" {
			t.Errorf("SanitizeName(%q) = %q is not a usable name", c.raw, got)
		}
	}
}

func TestSanitizeNameTruncatesOnRuneBoundary(t *testing.T) {
	long := strings.Repeat("测", 200) + ".pdf" // 600+ bytes
	got := SanitizeName(long, 1)
	if len(got) > MaxNameBytes {
		t.Errorf("len(%q) = %d bytes, want <= %d", got, len(got), MaxNameBytes)
	}
	if !strings.HasSuffix(got, ".pdf") {
		t.Errorf("truncation dropped the extension: %q", got)
	}
	if !utf8Valid(got) {
		t.Errorf("truncation split a rune: %q", got)
	}

	ascii := strings.Repeat("a", 255) + ".txt"
	got = SanitizeName(ascii, 1)
	if len(got) > MaxNameBytes {
		t.Errorf("ascii name is %d bytes, want <= %d", len(got), MaxNameBytes)
	}
}

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == '\uFFFD' {
			return false
		}
	}
	return true
}

func TestResolvePathStaysInsideDestination(t *testing.T) {
	dest := t.TempDir()
	hostile := []string{"../../x", "/etc/passwd", "a/../../b", "..", "....//evil", "a\x00b"}

	for _, raw := range hostile {
		name := SanitizeName(raw, 1)
		path, err := ResolvePath(dest, "<msg@example.test>", name)
		if err != nil {
			t.Errorf("ResolvePath(%q) failed: %v", name, err)
			continue
		}
		if !strings.HasPrefix(path, dest+string(os.PathSeparator)) {
			t.Errorf("ResolvePath(%q) = %q, outside %q", name, path, dest)
		}
		if filepath.Dir(path) == dest {
			t.Errorf("ResolvePath(%q) = %q, want a per-message subdirectory", name, path)
		}
	}

	// A name that still carries a separator must be refused outright.
	if _, err := ResolvePath(dest, "id", "../escape"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("ResolvePath(../escape) err = %v, want ErrUnsafePath", err)
	}
}

func TestDirRefusesSymlinkedMessageDirectory(t *testing.T) {
	dest := t.TempDir()
	outside := t.TempDir()

	hash := MessageHash("<evil@example.test>")
	link := filepath.Join(dest, hash)
	if err := os.Symlink(outside, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if _, err := Dir(dest, "<evil@example.test>"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("Dir through a symlinked subdirectory err = %v, want ErrUnsafePath", err)
	}
}

func TestCreateNeverOverwrites(t *testing.T) {
	dest := t.TempDir()
	const msgID = "<msg@example.test>"

	dir, err := Dir(dest, msgID)
	if err != nil {
		t.Fatalf("Dir: %v", err)
	}
	existing := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(existing, []byte("original"), 0o600); err != nil {
		t.Fatalf("seed existing: %v", err)
	}

	w, err := Create(dest, msgID, "report.pdf", 1<<20)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := w.Write([]byte("new")); err != nil {
		t.Fatalf("write: %v", err)
	}
	res, err := w.Commit()
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if res.Name != "report-1.pdf" {
		t.Errorf("name = %q, want report-1.pdf", res.Name)
	}
	kept, err := os.ReadFile(existing)
	if err != nil || string(kept) != "original" {
		t.Errorf("existing file changed: %q (%v)", kept, err)
	}
}

func TestCreateRefusesSymlinkTarget(t *testing.T) {
	dest := t.TempDir()
	const msgID = "<symlink@example.test>"
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("do not touch"), 0o600); err != nil {
		t.Fatalf("seed victim: %v", err)
	}

	dir, err := Dir(dest, msgID)
	if err != nil {
		t.Fatalf("Dir: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "assoc.pdf")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	w, err := Create(dest, msgID, "assoc.pdf", 1<<20)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := w.Write([]byte("payload")); err != nil {
		t.Fatalf("write: %v", err)
	}
	res, err := w.Commit()
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if res.Name != "assoc-1.pdf" {
		t.Errorf("name = %q, want assoc-1.pdf (the symlink counts as taken)", res.Name)
	}
	untouched, err := os.ReadFile(victim)
	if err != nil || string(untouched) != "do not touch" {
		t.Fatalf("victim was written through the symlink: %q (%v)", untouched, err)
	}
}

func TestWriterEnforcesLimitAndCleansUp(t *testing.T) {
	dest := t.TempDir()
	w, err := Create(dest, "<big@example.test>", "big.bin", 10)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := w.Write([]byte("0123456789")); err != nil {
		t.Fatalf("write within limit: %v", err)
	}
	if _, err := w.Write([]byte("x")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("write beyond limit err = %v, want ErrTooLarge", err)
	}
	w.Abort()

	dir, _ := Dir(dest, "<big@example.test>")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Errorf("aborted download left files behind: %v", names)
	}
}

func TestAbortLeavesNoPartialFile(t *testing.T) {
	dest := t.TempDir()
	w, err := Create(dest, "<cancel@example.test>", "half.bin", 1<<20)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := w.Write([]byte("partial")); err != nil {
		t.Fatalf("write: %v", err)
	}
	w.Abort()

	dir, _ := Dir(dest, "<cancel@example.test>")
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("cancelled download left %d file(s) behind", len(entries))
	}
}

func TestParallelWritersGetDistinctPaths(t *testing.T) {
	dest := t.TempDir()
	const msgID = "<parallel@example.test>"

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		paths []string
		errs  []error
	)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w, err := Create(dest, msgID, "report.pdf", 1<<20)
			if err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
				return
			}
			if _, err := w.Write([]byte{byte(i)}); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
				w.Abort()
				return
			}
			res, err := w.Commit()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			paths = append(paths, res.Path)
		}(i)
	}
	wg.Wait()

	if len(errs) > 0 {
		t.Fatalf("parallel writers failed: %v", errs)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			t.Errorf("two writers published %q", p)
		}
		seen[p] = true
		if !strings.HasPrefix(p, dest) {
			t.Errorf("%q escaped %q", p, dest)
		}
	}
}

func TestMessageHashIsStable(t *testing.T) {
	a := MessageHash("<x@example.test>")
	b := MessageHash("<x@example.test>")
	if a != b || len(a) != 16 {
		t.Errorf("MessageHash unstable: %q vs %q", a, b)
	}
	if MessageHash("") == MessageHash("<x@example.test>") {
		t.Error("empty Message-ID must not collide with a real one")
	}
}

func TestDefaultMaxIs50MiB(t *testing.T) {
	if DefaultMaxBytes != 50<<20 {
		t.Errorf("DefaultMaxBytes = %d, want %d (50 MiB)", DefaultMaxBytes, int64(50<<20))
	}
}
