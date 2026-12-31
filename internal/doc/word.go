package doc

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

func readDOCX(b []byte) (*Doc, error) {
	a, err := openZip(b, "Word file")
	if err != nil {
		return nil, err
	}
	d := &Doc{}
	ok, err := a.word("word/document.xml", d, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("this is not a Word file")
	}
	for n := range a.files {
		if heading.MatchString(n) {
			if _, err := a.word(n, d, true); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

var heading = regexp.MustCompile(`^word/(header|footer)\d*\.xml$`)

func (a *archive) word(name string, d *Doc, head bool) (bool, error) {
	var text strings.Builder
	depth, skip, paras, tables, row, col, size := 0, 0, 0, 0, 0, 0, 0
	var cell []string
	flow := func() *Part {
		k := "paragraph"
		if head {
			k = "header"
		}
		if n := len(d.Parts); n == 0 || d.Parts[n-1].Kind != k {
			d.Parts = append(d.Parts, Part{Kind: k})
		}
		return &d.Parts[len(d.Parts)-1]
	}
	return a.walk(name, func(p []string, t xml.Token) error {
		switch x := t.(type) {
		case xml.StartElement:
			switch x.Name.Local {
			case "del", "moveFrom", "Fallback", "instrText":
				skip++
			case "tbl":
				if depth++; depth == 1 {
					tables++
					row = 0
					d.Parts = append(d.Parts, Part{Kind: "table", Name: fmt.Sprint(tables)})
				}
			case "tr":
				if depth == 1 {
					row++
					col = 0
					q := &d.Parts[len(d.Parts)-1]
					q.Rows = append(q.Rows, Row{N: row})
				}
			case "tc":
				if depth == 1 {
					cell = nil
				}
			case "tab":
				if in(p[:len(p)-1], "r") {
					text.WriteString("\t")
				}
			case "br", "cr":
				text.WriteByte(' ')
			case "noBreakHyphen":
				text.WriteByte('-')
			}
		case xml.CharData:
			if in(p, "t") && skip == 0 {
				if size += len(x); size > 20<<20 {
					return errBomb
				}
				text.Write(x)
			}
		case xml.EndElement:
			switch x.Name.Local {
			case "del", "moveFrom", "Fallback", "instrText":
				skip--
			case "tbl":
				depth--
			case "p":
				s := strings.TrimSpace(text.String())
				if depth == 0 {
					paras++
				}
				if s == "" {
					text.Reset()
					return nil
				}
				text.Reset()
				if depth > 0 {
					cell = append(cell, s)
				} else {
					q := flow()
					q.Rows = append(q.Rows, Row{paras, cells(s)})
				}
			case "tc":
				if depth != 1 {
					return nil
				}
				q := &d.Parts[len(d.Parts)-1]
				if len(cell) > 0 && q.Kind == "table" && len(q.Rows) > 0 {
					s := strings.Join(cell, " ")
					r := &q.Rows[len(q.Rows)-1]
					r.Cells = append(r.Cells, Cell{Col: col, Text: s, Kind: typed(s)})
				}
				col++
			}
		}
		return nil
	})
}

var gapRe = regexp.MustCompile(`\{\{\s*([^{}]{1,80}?)\s*\}\}`)

// Gaps lists the names in double braces of a template, in the order in which they come.
func Gaps(name string, b []byte) ([]string, error) {
	out := []string{}
	_, err := Fill(name, b, func(g string) string {
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
		return ""
	})
	return out, err
}

// Fill replaces {{Name}} in a letter. Word files and plain texts can be templates.
func Fill(name string, b []byte, get func(string) string) ([]byte, error) {
	put := func(s string) string {
		return gapRe.ReplaceAllStringFunc(s, func(m string) string { return get(gapRe.FindStringSubmatch(m)[1]) })
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".md":
		s, err := decode(b)
		if err != nil {
			return nil, err
		}
		return []byte(put(s)), nil
	case ".docx":
	default:
		return nil, errors.New("a template must be a .docx, .txt or .md file")
	}
	a, err := openZip(b, "Word file")
	if err != nil {
		return nil, err
	}
	if a.files["word/document.xml"] == nil {
		return nil, errors.New("this is not a Word file")
	}
	// a letter made from a template must not fetch anything when somebody opens it
	for n := range a.files {
		if strings.HasSuffix(n, "vbaproject.bin") {
			return nil, errors.New("the template has macros in it")
		}
		if !strings.HasSuffix(n, ".rels") {
			continue
		}
		if _, err := a.walk(n, func(_ []string, t xml.Token) error {
			if e, ok := t.(xml.StartElement); ok && strings.EqualFold(attr(e, "TargetMode"), "External") && !strings.HasSuffix(attr(e, "Type"), "/hyperlink") {
				return errors.New("the template loads something from another place when it is opened, so it is not used")
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range z.File {
		n := strings.ToLower(f.Name)
		if n != "word/document.xml" && !heading.MatchString(n) {
			if err := w.Copy(f); err != nil {
				return nil, errors.New("a part of the template cannot be copied")
			}
			continue
		}
		rc, err := a.open(n)
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, errors.New("the template is damaged or far too large")
		}
		if raw, err = fillXML(raw, put); err != nil {
			return nil, err
		}
		p, err := w.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := p.Write(raw); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// piece is one <w:t> with its place in the file. Word cuts a placeholder into several of them.
type piece struct {
	from, body, end int // start of the tag, start and end of the text
	text            string
}

func fillXML(raw []byte, put func(string) string) ([]byte, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	var out bytes.Buffer
	last := 0
	var open [][]piece // of the paragraphs around this place
	var cur *piece
	type edit struct {
		p    piece
		text string
	}
	var edits []edit
	if err := walk(d, func(_ []string, t xml.Token) error {
		at := int(d.InputOffset())
		switch x := t.(type) {
		case xml.StartElement:
			switch x.Name.Local {
			case "p":
				open = append(open, nil)
			case "t":
				if len(open) > 0 {
					cur = &piece{from: bytes.LastIndexByte(raw[:at], '<'), body: at}
				}
			}
		case xml.CharData:
			if cur != nil {
				cur.text += string(x)
			}
		case xml.EndElement:
			switch x.Name.Local {
			case "t":
				if cur != nil {
					cur.end = max(cur.body, bytes.LastIndexByte(raw[:at], '<'))
					if cur.text != "" {
						open[len(open)-1] = append(open[len(open)-1], *cur)
					}
					cur = nil
				}
			case "p":
				if len(open) == 0 {
					return nil
				}
				ps := open[len(open)-1]
				open = open[:len(open)-1]
				all := ""
				for _, p := range ps {
					all += p.text
				}
				if !gapRe.MatchString(all) {
					return nil
				}
				// each found place goes completely into the piece in which it begins
				news, pos, k := make([]string, len(ps)), 0, 0
				ends := make([]int, len(ps))
				for i, p := range ps {
					pos += len(p.text)
					ends[i] = pos
				}
				keep := func(from, to int) {
					for from < to {
						for ends[k] <= from {
							k++
						}
						e := min(to, ends[k])
						news[k] += all[from:e]
						from = e
					}
				}
				pos = 0
				for _, m := range gapRe.FindAllStringIndex(all, -1) {
					keep(pos, m[0])
					j := k
					for ends[j] <= m[0] {
						j++
					}
					news[j] += put(all[m[0]:m[1]])
					pos = m[1]
				}
				keep(pos, len(all))
				for i, p := range ps {
					if news[i] != p.text {
						edits = append(edits, edit{p, news[i]})
					}
				}
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	slices.SortFunc(edits, func(a, b edit) int { return a.p.from - b.p.from })
	for _, e := range edits {
		tag := string(raw[e.p.from:e.p.body])
		name := strings.TrimPrefix(strings.FieldsFunc(tag, func(r rune) bool { return r == ' ' || r == '>' || r == '\n' || r == '\t' || r == '\r' })[0], "<")
		out.Write(raw[last:e.p.from])
		out.WriteString("<" + name + ` xml:space="preserve">` + clean(strings.ReplaceAll(e.text, "\n", " ")))
		last = e.p.end
	}
	out.Write(raw[last:])
	return out.Bytes(), nil
}
