// Package plain makes foreign text safe to show and compares words without regard to case.
//
// Names of files, their contents and answers of models may hold signs that
// cannot be seen or that turn the direction of what is read.
package plain

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Line makes one line safe: control characters, broken bytes, line ends and
// characters that change the direction of text become visible signs.
func Line(s string) string { return clean(s, false) }

// Text is like Line and keeps line ends.
func Text(s string) string {
	if strings.Contains(s, "\r\n") {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	return clean(s, true)
}

func clean(s string, lines bool) string {
	ok := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 && (c != '\n' || !lines) || c >= 0x7f {
			ok = false
			break
		}
	}
	if ok {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n' && lines:
			b.WriteByte('\n')
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20:
			b.WriteRune(0x2400 + r)
		case r == 0x7f:
			b.WriteRune(0x2421)
		case r >= 0x80 && r < 0xa0:
			fmt.Fprintf(&b, `\x%02x`, r)
		case Hidden(r):
			fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
		i += n
	}
	return b.String()
}

// Hidden reports characters that cannot be seen but change what is read:
// marks that turn the direction of text, tags and blanks without width.
// The joiners of Persian, Hindi and emoji (U+200C, U+200D) are not among them.
func Hidden(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0x061c,
		r == 0x200b, r == 0x2060, r == 0xfeff, r == 0x00ad, r == 0x2028, r == 0x2029, r >= 0xe0000 && r <= 0xe007f:
		return true
	}
	return false
}

// Cut shortens a line to n characters and marks the cut with an ellipsis.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	k := 0
	for i := range s {
		if k == n-1 && utf8.RuneCountInString(s[i:]) > 1 {
			return s[:i] + "…"
		}
		k++
	}
	return s
}

// Fold brings two spellings of the same word together, character by character,
// so that positions in the result are positions in the original. It is meant for searching.
func Fold(r rune) rune {
	l := unicode.ToLower(r)
	for f := unicode.SimpleFold(l); f != l; f = unicode.SimpleFold(f) {
		if f < l {
			l = f
		}
	}
	return unicode.ToLower(l)
}

// Find looks for a word without regard to case. It returns the place in bytes of s, or -1, -1.
func Find(s, word string) (int, int) {
	w := []rune(word)
	if len(w) == 0 {
		return -1, -1
	}
	for i, r := range w {
		w[i] = Fold(r)
	}
	for i, r := range s {
		if Fold(r) != w[0] {
			continue
		}
		k, end := 0, i
		for j, q := range s[i:] {
			if Fold(q) != w[k] {
				break
			}
			k++
			end = i + j + utf8.RuneLen(q)
			if q == utf8.RuneError {
				_, n := utf8.DecodeRuneInString(s[i+j:])
				end = i + j + n
			}
			if k == len(w) {
				return i, end
			}
		}
	}
	return -1, -1
}
