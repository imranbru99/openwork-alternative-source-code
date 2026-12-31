package pdf

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"errors"
	"io"
	"regexp"
)

// Errors that are worth telling the person who uploaded the file.
var (
	ErrNotPDF    = errors.New("this is not a PDF file")
	ErrEncrypted = errors.New("the PDF is protected by a password")
	ErrDamaged   = errors.New("the PDF is damaged and has no readable pages")
)

const (
	maxStream = 48 << 20  // decoded bytes of one stream
	maxTotal  = 192 << 20 // decoded bytes of one file
)

type file struct {
	objs   map[int]any
	root   dict
	budget int
}

var objRe = regexp.MustCompile(`(\d{1,9})[ \t\r\n\f\x00]+\d{1,5}[ \t\r\n\f\x00]+obj`)

// open collects every object by walking through the file. It does not trust the
// cross-reference table, so files with a broken table can be read as well. A
// later definition of an object replaces an earlier one, as in edited files.
func open(b []byte) (*file, error) {
	if i := bytes.Index(b[:min(len(b), 1024)], []byte("%PDF-")); i < 0 {
		return nil, ErrNotPDF
	}
	f := &file{objs: map[int]any{}, budget: maxTotal}
	encrypted := false
	trailer := func(d dict) {
		if _, ok := d["Encrypt"]; ok {
			encrypted = true
		}
		if r, ok := d["Root"].(ref); ok {
			if _, isRef := f.objs[int(r)]; isRef || f.root == nil {
				f.root = dict{"Root": r}
			}
		}
	}
	for p := 0; p < len(b) && len(f.objs) < 500000; {
		m := objRe.FindSubmatchIndex(b[p:])
		end := len(b)
		if m != nil {
			end = p + m[0]
		}
		for q := p; q < end; { // trailers sit between objects
			i := bytes.Index(b[q:end], []byte("trailer"))
			if i < 0 {
				break
			}
			q += i + 7
			if v, _ := (&lexer{b: b[:end], p: q}).next(0, true); v != nil {
				if d, ok := v.(dict); ok {
					trailer(d)
				}
			}
		}
		if m == nil {
			break
		}
		n, _ := number(string(b[p+m[2] : p+m[3]]))
		l := &lexer{b: b, p: p + m[1]}
		v, err := l.next(0, true)
		p = max(l.p, p+m[1])
		if err != nil && v == nil {
			continue
		}
		d, isDict := v.(dict)
		if isDict {
			l.skip()
			if bytes.HasPrefix(b[l.p:], []byte("stream")) {
				s := l.p + 6
				if s < len(b) && b[s] == '\r' {
					s++
				}
				if s < len(b) && b[s] == '\n' {
					s++
				}
				e := -1
				if n, ok := d["Length"].(float64); ok && n >= 0 && s+int(n) <= len(b) {
					t := &lexer{b: b, p: s + int(n)}
					t.skip()
					if bytes.HasPrefix(b[t.p:], []byte("endstream")) {
						e = s + int(n)
					}
				}
				if e < 0 {
					if i := bytes.Index(b[s:], []byte("endstream")); i >= 0 {
						e = s + i
					} else {
						e = len(b)
					}
				}
				st := &stream{dict: d, raw: b[s:e]}
				v, p = st, e
				switch d["Type"] {
				case name("XRef"):
					trailer(d)
				case name("ObjStm"):
					f.unpack(st)
				}
			}
		}
		f.objs[int(n)] = v
	}
	if encrypted {
		return nil, ErrEncrypted
	}
	root := dict{}
	if f.root != nil {
		root = f.dict(f.root["Root"])
	}
	if root["Pages"] == nil {
		for _, o := range f.objs {
			if d, ok := o.(dict); ok && d["Type"] == name("Catalog") {
				root = d
			}
		}
	}
	f.root = root
	return f, nil
}

func (f *file) unpack(s *stream) {
	b := f.decode(s)
	n, first := f.int(s.dict["N"]), f.int(s.dict["First"])
	if first <= 0 || first > len(b) {
		return
	}
	h := &lexer{b: b[:first]}
	for i := 0; i < n && i < 100000; i++ {
		id, e1 := h.next(0, false)
		off, e2 := h.next(0, false)
		if e1 != nil || e2 != nil {
			return
		}
		a, ok := id.(float64)
		o, ok2 := off.(float64)
		if !ok || !ok2 || o < 0 || first+int(o) >= len(b) {
			continue
		}
		if v, err := (&lexer{b: b, p: first + int(o)}).next(0, true); err == nil {
			f.objs[int(a)] = v
		}
	}
}

func (f *file) get(v any) any {
	for range 20 {
		r, ok := v.(ref)
		if !ok {
			return v
		}
		v = f.objs[int(r)]
	}
	return nil
}

func (f *file) dict(v any) dict {
	switch x := f.get(v).(type) {
	case dict:
		return x
	case *stream:
		return x.dict
	}
	return nil
}

func (f *file) arr(v any) array { a, _ := f.get(v).(array); return a }

func (f *file) num(v any) float64 { n, _ := f.get(v).(float64); return n }

func (f *file) int(v any) int { return int(f.num(v)) }

func (f *file) nums(v any) []float64 {
	out := []float64{}
	for _, x := range f.arr(v) {
		out = append(out, f.num(x))
	}
	return out
}

// filters returns the filter names and their parameters.
func (f *file) filters(d dict) ([]name, []dict) {
	fs, ps := []name{}, []dict{}
	v, pv := f.get(d["Filter"]), f.get(d["DecodeParms"])
	if n, ok := v.(name); ok {
		return []name{n}, []dict{f.dict(pv)}
	}
	a, pa := f.arr(v), f.arr(pv)
	for i, x := range a {
		n, _ := f.get(x).(name)
		fs = append(fs, n)
		var p dict
		if i < len(pa) {
			p = f.dict(pa[i])
		}
		ps = append(ps, p)
	}
	return fs, ps
}

// decode undoes every filter except those of pictures.
func (f *file) decode(s *stream) []byte {
	b, _ := f.decodeUntil(s)
	return b
}

func (f *file) decodeUntil(s *stream) ([]byte, name) {
	b := s.raw
	fs, ps := f.filters(s.dict)
	if len(fs) > 8 {
		return nil, ""
	}
	for i, n := range fs {
		switch n {
		case "FlateDecode", "Fl":
			z, err := zlib.NewReader(bytes.NewReader(b))
			if err != nil {
				return nil, ""
			}
			b = f.read(z)
		case "LZWDecode", "LZW":
			early := 1
			if v, ok := f.get(ps[i]["EarlyChange"]).(float64); ok {
				early = int(v)
			}
			b = f.spend(unlzw(b, early))
		case "ASCIIHexDecode", "AHx":
			v, _ := (&lexer{b: append([]byte("<"), b...)}).next(0, false)
			x, _ := v.(str)
			b = f.spend([]byte(x))
		case "ASCII85Decode", "A85":
			b = bytes.TrimPrefix(bytes.TrimSpace(b), []byte("<~"))
			if i := bytes.Index(b, []byte("~")); i >= 0 {
				b = b[:i]
			}
			b = f.read(ascii85.NewDecoder(bytes.NewReader(b)))
		case "RunLengthDecode", "RL":
			b = f.spend(unrun(b))
		case "Crypt":
		default:
			return b, n
		}
		b = f.predict(b, ps[i])
	}
	return b, ""
}

// read keeps whatever could be decoded before an error: many files have a damaged tail.
func (f *file) read(r io.Reader) []byte {
	b, _ := io.ReadAll(io.LimitReader(r, int64(min(maxStream, max(f.budget, 0)))))
	return f.spend(b)
}

func (f *file) spend(b []byte) []byte {
	if f.budget -= len(b); f.budget < 0 {
		return nil
	}
	return b
}

func (f *file) predict(b []byte, p dict) []byte {
	pr := f.int(p["Predictor"])
	if pr < 2 {
		return b
	}
	colors, bits, cols := max(1, f.int(p["Colors"])), f.int(p["BitsPerComponent"]), max(1, f.int(p["Columns"]))
	if bits == 0 {
		bits = 8
	}
	if colors > 32 || bits > 32 || cols > 1<<20 {
		return nil
	}
	bpp, row := max(1, colors*bits/8), (colors*bits*cols+7)/8
	if pr == 2 {
		if bits == 8 {
			for r := 0; r+row <= len(b); r += row {
				for i := bpp; i < row; i++ {
					b[r+i] += b[r+i-bpp]
				}
			}
		}
		return b
	}
	out, prev := make([]byte, 0, len(b)), make([]byte, row)
	for p := 0; p < len(b); p += row + 1 {
		cur := make([]byte, row)
		copy(cur, b[p+1:min(len(b), p+1+row)])
		for i := range cur {
			var a, u, c byte
			u = prev[i]
			if i >= bpp {
				a, c = cur[i-bpp], prev[i-bpp]
			}
			switch b[p] {
			case 1:
				cur[i] += a
			case 2:
				cur[i] += u
			case 3:
				cur[i] += byte((int(a) + int(u)) / 2)
			case 4:
				cur[i] += paeth(a, u, c)
			}
		}
		out, prev = append(out, cur...), cur
	}
	return out
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(n int) int { return max(n, -n) }

func unrun(b []byte) []byte {
	out := []byte{}
	for i := 0; i < len(b) && len(out) < maxStream; {
		n := int(b[i])
		i++
		switch {
		case n < 128:
			e := min(len(b), i+n+1)
			out = append(out, b[i:e]...)
			i = e
		case n > 128 && i < len(b):
			out = append(out, bytes.Repeat(b[i:i+1], 257-n)...)
			i++
		default:
			return out
		}
	}
	return out
}

func unlzw(b []byte, early int) []byte {
	type entry struct {
		prev int
		c    byte
		n    int
	}
	table := make([]entry, 258, 4096)
	for i := range 256 {
		table[i] = entry{-1, byte(i), 1}
	}
	out, bits, acc, have, last := []byte{}, 9, 0, 0, -1
	put := func(code int) {
		n := table[code].n
		at := len(out)
		out = append(out, make([]byte, n)...)
		for i := n - 1; i >= 0; i-- {
			out[at+i] = table[code].c
			code = table[code].prev
		}
	}
	for _, c := range b {
		acc, have = acc<<8|int(c), have+8
		for have >= bits {
			code := acc >> (have - bits) & (1<<bits - 1)
			have -= bits
			acc &= 1<<have - 1
			switch {
			case code == 256:
				table, bits, last = table[:258], 9, -1
				continue
			case code == 257 || code > len(table) || code == len(table) && last < 0 || len(out) > maxStream:
				return out
			}
			at := len(out)
			if code < len(table) {
				put(code)
				if last >= 0 && len(table) < 4096 {
					table = append(table, entry{last, out[at], table[last].n + 1})
				}
			} else {
				put(last)
				first := out[at]
				out = append(out, first)
				if len(table) < 4096 {
					table = append(table, entry{last, first, table[last].n + 1})
				}
			}
			last = code
			switch n := len(table) + early; {
			case n >= 2048:
				bits = 12
			case n >= 1024:
				bits = 11
			case n >= 512:
				bits = 10
			}
		}
	}
	return out
}
