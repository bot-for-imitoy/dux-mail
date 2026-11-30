// Package cli renders CLI output for dux-mail. It has no IMAP dependency of
// its own; it only formats the data structures produced by package mail.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// PrintJSON writes v as indented JSON to w.
func PrintJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// ShortTime formats a timestamp compactly for terminal display.
func ShortTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	now := time.Now()
	if t.Year() == now.Year() {
		return t.Format("01-02 15:04")
	}
	return t.Format("2006-01-02")
}

// runeWidth reports the terminal cell width of r: 2 for East Asian wide and
// fullwidth characters, 1 otherwise, 0 for combining marks. A dependency-free
// approximation is enough for tabular terminal output.
func runeWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 32 || (r >= 0x7f && r < 0xa0):
		return 0
	case r >= 0x0300 && r <= 0x036f: // combining diacritics
		return 0
	}
	if isWide(r) {
		return 2
	}
	return 1
}

// isWide covers the Unicode blocks that terminals render double-width:
// CJK, Hangul, Hiragana/Katakana, fullwidth forms and common emoji.
func isWide(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f, // Hangul Jamo
		r >= 0x2e80 && r <= 0x303e, // CJK radicals, Kangxi, CJK symbols
		r >= 0x3041 && r <= 0x33ff, // Hiragana .. CJK compatibility
		r >= 0x3400 && r <= 0x4dbf, // CJK ext A
		r >= 0x4e00 && r <= 0x9fff, // CJK unified ideographs
		r >= 0xa000 && r <= 0xa4cf, // Yi
		r >= 0xac00 && r <= 0xd7a3, // Hangul syllables
		r >= 0xf900 && r <= 0xfaff, // CJK compatibility ideographs
		r >= 0xfe30 && r <= 0xfe6f, // CJK compatibility forms
		r >= 0xff00 && r <= 0xff60, // fullwidth forms
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f, // emoji
		r >= 0x1f900 && r <= 0x1f9ff,
		r >= 0x20000 && r <= 0x3fffd: // CJK ext B+
		return true
	}
	return false
}

// DisplayWidth is the terminal cell width of s.
func DisplayWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

// Truncate shortens s to at most n terminal cells, adding an ellipsis when
// cut. It never splits a multi-byte rune.
func Truncate(s string, n int) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	if DisplayWidth(s) <= n {
		return s
	}
	var b strings.Builder
	width := 0
	for _, r := range s {
		w := runeWidth(r)
		if width+w > n-1 {
			break
		}
		b.WriteRune(r)
		width += w
	}
	return b.String() + "…"
}

// PadRight pads s with spaces to exactly n terminal cells, truncating first
// if it is too wide. Keeps columns aligned even with CJK subjects.
func PadRight(s string, n int) string {
	s = Truncate(s, n)
	return s + strings.Repeat(" ", n-DisplayWidth(s))
}

// DisplayName picks the best human label for a sender.
func DisplayName(fromName, fromAddr string) string {
	if fromName != "" {
		return fromName
	}
	if fromAddr != "" {
		if at := strings.Index(fromAddr, "@"); at > 0 {
			return fromAddr[:at]
		}
		return fromAddr
	}
	return "(unknown)"
}

// Row is one line of a mailbox listing, decoupled from the mail package so
// that this package stays dependency-free.
type Row struct {
	UID      uint32
	Subject  string
	FromName string
	FromAddr string
	Date     time.Time
	Seen     bool
}

// PrintInbox renders a mailbox listing as an aligned table.
func PrintInbox(w io.Writer, mailbox string, total uint32, rows []Row, notices []string) {
	for _, n := range notices {
		fmt.Fprintf(w, "# %s\n", n)
	}
	fmt.Fprintf(w, "%s — %d message(s) total, showing %d\n", mailbox, total, len(rows))
	if len(rows) == 0 {
		fmt.Fprintln(w, "(no messages)")
		return
	}
	fmt.Fprintf(w, "%s %s %s %s %s\n",
		PadRight("#", 3), PadRight("UID", 7), PadRight("FROM", 18),
		PadRight("DATE", 12), "SUBJECT")
	for i, m := range rows {
		mark := " "
		if !m.Seen {
			mark = "*"
		}
		fmt.Fprintf(w, "%s %s %s %s %s\n",
			PadRight(fmt.Sprintf("%d%s", i+1, mark), 3),
			PadRight(fmt.Sprintf("%d", m.UID), 7),
			PadRight(DisplayName(m.FromName, m.FromAddr), 18),
			PadRight(ShortTime(m.Date), 12),
			Truncate(m.Subject, 56))
	}
	fmt.Fprintf(w, "\n(* = unread; use `dmail cli message <uid>` for the body)\n")
}

// Fail prints an error to stderr in a uniform format.
func Fail(prefix string, err error) {
	fmt.Fprintf(os.Stderr, "%s: %s\n", prefix, err.Error())
}
