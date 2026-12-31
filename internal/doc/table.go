package doc

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

func readCSV(b []byte) (*Doc, error) {
	s, err := decode(b)
	if err != nil {
		return nil, err
	}
	r := csv.NewReader(strings.NewReader(s))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord = comma(s), true, -1
	p, n := Part{Kind: "csv"}, 0
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("the table is damaged: a quotation mark is not closed")
		}
		line, _ := r.FieldPos(0)
		row := Row{N: line}
		for i, t := range rec {
			if t = strings.TrimSpace(t); t == "" {
				continue
			}
			c := Cell{Col: i, Text: t, Kind: typed(t)}
			if t[0] == '=' {
				c.Kind, c.Doubt = Unknown, "a formula stands here, not its result"
			}
			row.Cells = append(row.Cells, c)
		}
		if n += len(rec); n > mostCells {
			return nil, errors.New("the table has more than a million cells")
		}
		if len(row.Cells) > 0 {
			p.Rows = append(p.Rows, row)
		}
	}
	return &Doc{Parts: []Part{p}}, nil
}

// comma finds the sign between the columns: the one that comes most evenly in the first lines.
func comma(s string) rune {
	best, sign := 0, ','
	for _, c := range []rune{';', '\t', ',', '|'} {
		counts, quoted, n := []int{}, false, 0
		for _, r := range s[:min(len(s), 20000)] {
			switch {
			case r == '"':
				quoted = !quoted
			case r == c && !quoted:
				n++
			case r == '\n' && !quoted:
				counts, n = append(counts, n), 0
			}
		}
		counts = append(counts, n)
		if len(counts) > 1 {
			counts = counts[:len(counts)-1]
		}
		same, often := 0, map[int]int{} // a title above the table has no columns
		for _, k := range counts {
			if k > 0 {
				often[k]++
				same = max(same, often[k])
			}
		}
		if same > best {
			best, sign = same, c
		}
	}
	return sign
}

const (
	mostParts = 5000
	unpacked  = 160 << 20
	nesting   = 200
)

type archive struct {
	files map[string]*zip.File
	left  int64
}

func openZip(b []byte, what string) (*archive, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		if bytes.HasPrefix(b, []byte("\xd0\xcf\x11\xe0")) {
			return nil, errors.New("the file is protected with a password, or has the format of an old Office version")
		}
		return nil, errors.New("this is not a readable " + what)
	}
	if len(z.File) > mostParts {
		return nil, errBomb
	}
	a := &archive{map[string]*zip.File{}, unpacked}
	for _, f := range z.File {
		n := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/"))
		if a.files[n] != nil {
			return nil, errors.New("the file holds a part twice, so it was not read")
		}
		a.files[n] = f
	}
	return a, nil
}

func (a *archive) open(name string) (io.ReadCloser, error) {
	f := a.files[strings.ToLower(name)]
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, errors.New("a part of the file cannot be unpacked")
	}
	return struct {
		io.Reader
		io.Closer
	}{&bounded{rc, &a.left}, rc}, nil
}

// walk calls fn for each start, text and end. path holds the names of the open elements.
func (a *archive) walk(name string, fn func(path []string, t xml.Token) error) (bool, error) {
	rc, err := a.open(name)
	if rc == nil {
		return false, err
	}
	defer func() { _ = rc.Close() }()
	return true, walk(xml.NewDecoder(rc), fn)
}

func walk(d *xml.Decoder, fn func([]string, xml.Token) error) error {
	d.CharsetReader = func(string, io.Reader) (io.Reader, error) {
		return nil, errors.New("the file is not written in UTF-8")
	}
	open := []string{}
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			if errors.Is(err, errBomb) {
				return errBomb
			}
			return errors.New("the file is damaged")
		}
		switch x := t.(type) {
		case xml.StartElement:
			if open = append(open, x.Name.Local); len(open) > nesting || len(x.Attr) > 500 {
				return errBomb
			}
		case xml.Directive:
			if strings.Contains(strings.ToUpper(string(x)), "ENTITY") {
				return errors.New("the file declares its own signs, which office files do not do, so it was not read")
			}
			continue
		case xml.EndElement, xml.CharData:
		default:
			continue
		}
		if err := fn(open, t); err != nil {
			return err
		}
		if _, ok := t.(xml.EndElement); ok {
			open = open[:len(open)-1]
		}
	}
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func in(p []string, name string) bool { return len(p) > 0 && p[len(p)-1] == name }

func inside(p []string, name string) bool {
	for _, x := range p {
		if x == name {
			return true
		}
	}
	return false
}

func dateFormat(id int, custom map[int]string) bool {
	if id >= 14 && id <= 17 || id == 22 || id >= 27 && id <= 31 || id == 36 || id >= 50 && id <= 58 {
		return true
	}
	f, quoted, square := custom[id], false, false
	for i := 0; i < len(f); i++ {
		switch c := f[i] | 0x20; {
		case f[i] == '"':
			quoted = !quoted
		case f[i] == '[':
			square = true
		case f[i] == ']':
			square = false
		case f[i] == '\\':
			i++
		case !quoted && !square && (c == 'y' || c == 'd'):
			return true
		}
	}
	return false
}

func readXLSX(b []byte) (*Doc, error) {
	a, err := openZip(b, "Excel file")
	if err != nil {
		return nil, err
	}
	type sheet struct{ name, id, state string }
	sheets, targets, old := []sheet{}, map[string]string{}, false
	ok, err := a.walk("xl/workbook.xml", func(p []string, t xml.Token) error {
		if e, is := t.(xml.StartElement); is {
			switch e.Name.Local {
			case "sheet":
				s := sheet{name: attr(e, "name"), state: attr(e, "state")}
				for _, x := range e.Attr {
					if x.Name.Local == "id" && x.Name.Space != "" {
						s.id = x.Value
					}
				}
				sheets = append(sheets, s)
			case "workbookPr":
				old = attr(e, "date1904") == "1" || attr(e, "date1904") == "true"
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("this is not an Excel file")
	}
	if _, err = a.walk("xl/_rels/workbook.xml.rels", func(_ []string, t xml.Token) error {
		if e, is := t.(xml.StartElement); is && e.Name.Local == "Relationship" && !strings.EqualFold(attr(e, "TargetMode"), "External") {
			g := attr(e, "Target")
			if !strings.HasPrefix(g, "/") {
				g = path.Join("xl", g)
			}
			targets[attr(e, "Id")] = strings.TrimPrefix(g, "/")
		}
		return nil
	}); err != nil {
		return nil, err
	}
	shared, cur := []string{}, strings.Builder{}
	size := 0
	if _, err = a.walk("xl/sharedStrings.xml", func(p []string, t xml.Token) error {
		switch x := t.(type) {
		case xml.StartElement:
			if x.Name.Local == "si" {
				cur.Reset()
			}
		case xml.CharData:
			if in(p, "t") && !inside(p, "rPh") {
				cur.Write(x)
			}
		case xml.EndElement:
			if x.Name.Local == "si" {
				if size += cur.Len(); size > 60<<20 || len(shared) > 2*mostCells {
					return errBomb
				}
				shared = append(shared, cur.String())
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	formats, custom := []bool{}, map[int]string{}
	ids := []int{}
	if _, err = a.walk("xl/styles.xml", func(p []string, t xml.Token) error {
		if e, is := t.(xml.StartElement); is {
			switch {
			case e.Name.Local == "numFmt" && len(custom) < 5000:
				n, _ := strconv.Atoi(attr(e, "numFmtId"))
				custom[n] = attr(e, "formatCode")
			case e.Name.Local == "xf" && inside(p, "cellXfs") && len(ids) < 100000:
				n, _ := strconv.Atoi(attr(e, "numFmtId"))
				ids = append(ids, n)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, id := range ids {
		formats = append(formats, dateFormat(id, custom))
	}
	d, total := &Doc{}, 0
	for _, s := range sheets {
		p := Part{Kind: "sheet", Name: s.name}
		var row *Row
		var ce struct {
			typ, val, text string
			style, col     int
			formula        bool
		}
		at := 0
		ok, err := a.walk(targets[s.id], func(open []string, t xml.Token) error {
			switch x := t.(type) {
			case xml.StartElement:
				switch x.Name.Local {
				case "row":
					at++
					if n, e := strconv.Atoi(attr(x, "r")); e == nil && n > 0 && n <= 1<<20 {
						at = n
					}
					p.Rows = append(p.Rows, Row{N: at})
					row = &p.Rows[len(p.Rows)-1]
					ce.col = -1
				case "c":
					ce.typ, ce.val, ce.text, ce.formula = attr(x, "t"), "", "", false
					ce.style, _ = strconv.Atoi(attr(x, "s"))
					ce.col++
					if c, ok := column(attr(x, "r")); ok {
						ce.col = c
					}
				case "f":
					ce.formula = true
				}
			case xml.CharData:
				if in(open, "v") {
					ce.val += string(x)
				} else if in(open, "t") && inside(open, "is") {
					ce.text += string(x)
				}
			case xml.EndElement:
				if x.Name.Local != "c" || row == nil {
					return nil
				}
				if total++; total > mostCells {
					return errors.New("the file has more than a million cells")
				}
				c := Cell{Col: ce.col, Kind: Text, Text: strings.TrimSpace(ce.val)}
				switch ce.typ {
				case "s":
					n, e := strconv.Atoi(c.Text)
					if e != nil || n < 0 || n >= len(shared) {
						return errors.New("the file is damaged")
					}
					c.Text = strings.TrimSpace(shared[n])
				case "inlineStr":
					c.Text = strings.TrimSpace(ce.text)
				case "str":
				case "b":
					c.Text = map[string]string{"1": "yes", "0": "no"}[c.Text]
				case "e":
					c.Kind, c.Doubt = Unknown, "the cell shows the error "+c.Text
				case "d":
					c.Kind = Day
					if len(c.Text) > 10 {
						c.Text = c.Text[:10]
					}
				default:
					if c.Text == "" {
						break
					}
					n, ok := value.Float(c.Text)
					if !ok {
						return errors.New("the file is damaged")
					}
					c.Kind, c.Text = Number, n.String()
					if ce.style >= 0 && ce.style < len(formats) && formats[ce.style] {
						if day, ok := serial(c.Text, old); ok {
							c.Kind, c.Text = Day, day
						}
					}
				}
				if ce.formula && c.Text == "" {
					c.Kind, c.Text, c.Doubt = Unknown, "?", "a formula without a stored result; open the file in a spreadsheet program and save it"
				}
				if c.Text != "" {
					row.Cells = append(row.Cells, c)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if !ok {
			d.Notes = append(d.Notes, "the sheet “"+s.name+"” could not be found in the file")
			continue
		}
		if s.state == "hidden" || s.state == "veryHidden" {
			d.Notes = append(d.Notes, "the sheet “"+s.name+"” is hidden and was read as well")
		}
		keep := p.Rows[:0]
		for _, r := range p.Rows {
			if len(r.Cells) > 0 {
				keep = append(keep, r)
			}
		}
		p.Rows = keep
		d.Parts = append(d.Parts, p)
	}
	return d, nil
}

func column(ref string) (int, bool) {
	n := 0
	for i := 0; i < len(ref); i++ {
		if ref[i] < 'A' || ref[i] > 'Z' {
			break
		}
		if n = n*26 + int(ref[i]-'A') + 1; n > 16384 {
			return 0, false
		}
	}
	return n - 1, n > 0
}

// serial turns the number of a day into a date. Excel counts a 29 February 1900 that never was.
func serial(s string, old bool) (string, bool) {
	w, _, _ := strings.Cut(s, ".")
	n, err := strconv.Atoi(w)
	if err != nil || n < 1 || n > 2958465 {
		return "", false
	}
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if old {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	} else if n < 61 {
		n++
	}
	return base.AddDate(0, 0, n).Format("2006-01-02"), true
}

func toSerial(day string) (int, bool) {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0, false
	}
	n := int(t.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	return n, n >= 61
}

// Out is a cell to write.
type Out struct {
	Text string
	Kind byte
	Link string // address, or path relative to the table
	Mark bool   // shown in a colour, because somebody should look at it
	Sum  bool   // the sum of the column above
	Bold bool
}

// OutSheet is a sheet to write. The first row is the heading.
type OutSheet struct {
	Name string
	Rows [][]Out
}

var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func clean(s string) string {
	return xmlText.Replace(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD")))
}

const xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

// WriteXLSX makes an Excel file. Numbers keep every digit: those with more than
// 15, which a spreadsheet would round, are written as text.
func WriteXLSX(sheets []OutSheet) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	put := func(name, body string) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)})
		if err == nil {
			_, err = io.WriteString(w, xmlHead+body)
		}
		return err
	}
	types, book, rels := "", "", ""
	for i, s := range sheets {
		n := i + 1
		types += fmt.Sprintf(`<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		name := strings.NewReplacer("[", "(", "]", ")", ":", " ", "*", " ", "?", " ", "/", " ", `\`, " ").Replace(s.Name)
		if r := []rune(name); len(r) > 31 {
			name = string(r[:31])
		}
		book += fmt.Sprintf(`<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, clean(name), n, n)
		rels += fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, n, n)
		var x strings.Builder
		wide := []int{}
		links, lrels := "", ""
		for ri, row := range s.Rows {
			fmt.Fprintf(&x, `<row r="%d">`, ri+1)
			for ci, c := range row {
				for len(wide) <= ci {
					wide = append(wide, 8)
				}
				wide[ci] = min(60, max(wide[ci], len([]rune(c.Text))+2))
				if c.Text == "" {
					continue
				}
				ref, style := Letters(ci)+strconv.Itoa(ri+1), 0
				if ri == 0 || c.Bold || c.Sum {
					style = 1
				}
				if c.Link != "" {
					style = 2
					k := strings.Count(links, "<hyperlink ") + 1
					links += fmt.Sprintf(`<hyperlink ref="%s" r:id="rId%d"/>`, ref, k)
					lrels += fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="%s" TargetMode="External"/>`, k, clean(c.Link))
				}
				kind, plain := c.Kind, strings.Trim(c.Text, "-.")
				if kind == Number && len(strings.TrimLeft(strings.Replace(plain, ".", "", 1), "0")) > 15 {
					kind = Text
				}
				day, okDay := 0, false
				if kind == Day {
					if day, okDay = toSerial(c.Text); !okDay {
						kind = Text
					}
				}
				if c.Mark {
					style += 4
				}
				switch {
				case kind == Day:
					fmt.Fprintf(&x, `<c r="%s" s="%d"><v>%d</v></c>`, ref, map[bool]int{false: 3, true: 7}[c.Mark], day)
				case kind == Number && c.Sum:
					fmt.Fprintf(&x, `<c r="%s" s="%d"><f>SUM(%s2:%s%d)</f><v>%s</v></c>`, ref, style, Letters(ci), Letters(ci), ri, c.Text)
				case kind == Number:
					fmt.Fprintf(&x, `<c r="%s" s="%d"><v>%s</v></c>`, ref, style, c.Text)
				default:
					fmt.Fprintf(&x, `<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, style, clean(c.Text))
				}
			}
			x.WriteString("</row>")
		}
		cols := ""
		for ci, w := range wide {
			cols += fmt.Sprintf(`<col min="%d" max="%d" width="%d" customWidth="1"/>`, ci+1, ci+1, w)
		}
		if cols != "" {
			cols = "<cols>" + cols + "</cols>"
		}
		if links != "" {
			links = "<hyperlinks>" + links + "</hyperlinks>"
			if err := put(fmt.Sprintf("xl/worksheets/_rels/sheet%d.xml.rels", n), `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`+lrels+`</Relationships>`); err != nil {
				return nil, err
			}
		}
		if err := put(fmt.Sprintf("xl/worksheets/sheet%d.xml", n), `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`+cols+`<sheetData>`+x.String()+`</sheetData>`+links+`</worksheet>`); err != nil {
			return nil, err
		}
	}
	xf := func(fill int) string {
		return fmt.Sprintf(`<xf numFmtId="0" fontId="0" fillId="%d" borderId="0" xfId="0" applyFill="1"/><xf numFmtId="0" fontId="1" fillId="%d" borderId="0" xfId="0" applyFont="1" applyFill="1"/><xf numFmtId="0" fontId="2" fillId="%d" borderId="0" xfId="0" applyFont="1" applyFill="1"/><xf numFmtId="14" fontId="0" fillId="%d" borderId="0" xfId="0" applyNumberFormat="1" applyFill="1"/>`, fill, fill, fill, fill)
	}
	for _, f := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` + types + `</Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>` + book + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels + `<Relationship Id="rIdS" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="3"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font><font><u/><color rgb="FF2A3FA8"/><sz val="11"/><name val="Calibri"/></font></fonts><fills count="3"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill><fill><patternFill patternType="solid"><fgColor rgb="FFFFE9A8"/></patternFill></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf/></cellStyleXfs><cellXfs count="8">` + xf(0) + xf(2) + `</cellXfs></styleSheet>`},
	} {
		if err := put(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Safe keeps a spreadsheet from reading a text as a formula.
func Safe(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n\u00a0"); t != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(t)[0]) {
		if _, ok := value.Plain(s); !ok {
			return "'" + s
		}
	}
	return s
}

// WriteCSV makes a table with commas, in UTF-8 with the mark Excel wants.
func WriteCSV(rows [][]Out) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	for _, r := range rows {
		rec := make([]string, len(r))
		for i, c := range r {
			rec[i] = Safe(c.Text)
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
