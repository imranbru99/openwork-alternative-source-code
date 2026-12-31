// Package pdf reads the text, lines and pictures of PDF files and writes simple
// ones. It is pure Go, works without outside programs and treats every file as
// hostile: sizes, nesting and the number of drawing steps are limited.
package pdf

import (
	"bytes"
	"errors"
	"strconv"
)

type (
	name  string
	str   string
	dict  map[name]any
	array []any
	ref   int
	cmd   string
	// stream is a dictionary with its undecoded data.
	stream struct {
		dict dict
		raw  []byte
	}
)

var errSyntax = errors.New("pdf: unexpected end")

const maxDepth = 60

// lexer walks over PDF syntax. It is used for files, content streams and character maps.
type lexer struct {
	b []byte
	p int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelim(c byte) bool { return bytes.IndexByte([]byte("()<>[]{}/%"), c) >= 0 }

func (l *lexer) skip() {
	for l.p < len(l.b) {
		c := l.b[l.p]
		if c == '%' {
			for l.p < len(l.b) && l.b[l.p] != '\n' && l.b[l.p] != '\r' {
				l.p++
			}
		} else if !isSpace(c) {
			return
		} else {
			l.p++
		}
	}
}

func (l *lexer) word() string {
	s := l.p
	for l.p < len(l.b) && !isSpace(l.b[l.p]) && !isDelim(l.b[l.p]) {
		l.p++
	}
	return string(l.b[s:l.p])
}

// next reads one value. References such as “12 0 R” are resolved to ref only with refs set.
func (l *lexer) next(depth int, refs bool) (any, error) {
	l.skip()
	if l.p >= len(l.b) || depth > maxDepth {
		return nil, errSyntax
	}
	switch c := l.b[l.p]; c {
	case '/':
		l.p++
		return name(unhash(l.word())), nil
	case '(':
		return l.literal()
	case '<':
		if l.p+1 < len(l.b) && l.b[l.p+1] == '<' {
			l.p += 2
			d := dict{}
			for {
				l.skip()
				if l.p+1 < len(l.b) && l.b[l.p] == '>' && l.b[l.p+1] == '>' {
					l.p += 2
					return d, nil
				}
				k, err := l.next(depth+1, refs)
				if err != nil {
					return d, err
				}
				key, ok := k.(name)
				if !ok {
					continue
				}
				v, err := l.next(depth+1, refs)
				if err != nil {
					return d, err
				}
				d[key] = v
			}
		}
		l.p++
		out, hi, half := []byte{}, byte(0), false
		for l.p < len(l.b) {
			c := l.b[l.p]
			l.p++
			if c == '>' {
				break
			}
			v, ok := hexVal(c)
			if !ok {
				continue
			}
			if half {
				out = append(out, hi<<4|v)
			}
			hi, half = v, !half
		}
		if half {
			out = append(out, hi<<4)
		}
		return str(out), nil
	case '[':
		l.p++
		a := array{}
		for {
			l.skip()
			if l.p < len(l.b) && l.b[l.p] == ']' {
				l.p++
				return a, nil
			}
			v, err := l.next(depth+1, refs)
			if err != nil {
				return a, err
			}
			a = append(a, v)
		}
	case ']', '>', '{', '}', ')':
		l.p++
		return cmd(c), nil
	}
	w := l.word()
	switch w {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	if n, ok := number(w); ok {
		if refs && n >= 0 && n == float64(int(n)) {
			// look ahead for “0 R”
			at := l.p
			l.skip()
			if g := l.word(); g != "" && g[0] >= '0' && g[0] <= '9' {
				l.skip()
				if l.p < len(l.b) && l.b[l.p] == 'R' && (l.p+1 == len(l.b) || isSpace(l.b[l.p+1]) || isDelim(l.b[l.p+1])) {
					l.p++
					return ref(int(n)), nil
				}
			}
			l.p = at
		}
		return n, nil
	}
	return cmd(w), nil
}

func (l *lexer) literal() (any, error) {
	l.p++
	out, depth := []byte{}, 1
	for l.p < len(l.b) {
		c := l.b[l.p]
		l.p++
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return str(out), nil
			}
		case '\\':
			if l.p >= len(l.b) {
				return str(out), nil
			}
			c = l.b[l.p]
			l.p++
			switch c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r':
				if l.p < len(l.b) && l.b[l.p] == '\n' {
					l.p++
				}
				continue
			case '\n':
				continue
			default:
				if c >= '0' && c <= '7' {
					v := int(c - '0')
					for i := 0; i < 2 && l.p < len(l.b) && l.b[l.p] >= '0' && l.b[l.p] <= '7'; i++ {
						v = v*8 + int(l.b[l.p]-'0')
						l.p++
					}
					c = byte(v)
				}
			}
		}
		out = append(out, c)
	}
	return str(out), nil
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func unhash(s string) string {
	if !bytes.Contains([]byte(s), []byte("#")) {
		return s
	}
	out := []byte{}
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) {
			a, ok := hexVal(s[i+1])
			b, ok2 := hexVal(s[i+2])
			if ok && ok2 {
				out = append(out, a<<4|b)
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

func number(w string) (float64, bool) {
	if w == "" || !(w[0] >= '0' && w[0] <= '9' || w[0] == '-' || w[0] == '+' || w[0] == '.') {
		return 0, false
	}
	n, err := strconv.ParseFloat(w, 64)
	if err != nil || n > 1e12 || n < -1e12 || n != n {
		return 0, false
	}
	return n, true
}
