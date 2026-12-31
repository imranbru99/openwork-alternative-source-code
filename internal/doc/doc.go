// Package doc reads ordinary office files into rows and cells that remember
// where they stand, and writes tables and filled-in letters.
//
// Every file is treated as hostile. Nothing in it is ever run or fetched:
// macros, formulas, links and embedded objects are data that stays unused.
package doc

import (
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/imranbru99/openwork-alternative-source-code/internal/pdf"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

// Limits of one file.
const (
	Largest   = 40 << 20
	mostCells = 1_000_000
	mostPages = 300
)

// Kinds of cells.
const (
	Text    = 't'
	Number  = 'n'
	Day     = 'd'
	Unknown = '?' // an error value, or a formula without a stored result
)

// Cell is a piece of a row.
type Cell struct {
	Col   int
	Text  string
	Kind  byte
	Doubt string // why the value cannot be trusted
}

// Row is a line of a text, a page or a table. N is its number there, from 1.
type Row struct {
	N     int
	Cells []Cell
}

// Part is a sheet, a page, a table or running text.
type Part struct {
	Kind string // sheet, csv, page, text, paragraph, table, header
	Name string
	Rows []Row
}

// Doc is a file as this program understands it.
type Doc struct {
	Parts []Part
	Notes []string // what could not be read
}

// At names a place so that a person finds it.
func (p *Part) At(r Row, col int) string {
	switch p.Kind {
	case "sheet":
		return fmt.Sprintf("sheet %s, cell %s%d", p.Name, Letters(col), r.N)
	case "csv":
		return fmt.Sprintf("line %d, column %d", r.N, col+1)
	case "page":
		return fmt.Sprintf("page %s, line %d", p.Name, r.N)
	case "table":
		return fmt.Sprintf("table %s, row %d, column %d", p.Name, r.N, col+1)
	case "paragraph":
		return fmt.Sprintf("paragraph %d", r.N)
	case "header":
		return "header or footer"
	}
	return fmt.Sprintf("line %d", r.N)
}

// Tabular reports parts whose first row can be a heading.
func (p *Part) Tabular() bool { return p.Kind == "sheet" || p.Kind == "csv" || p.Kind == "table" }

// Letters is the name of a column: 0 is A, 26 is AA.
func Letters(c int) string {
	s := ""
	for c++; c > 0; c = (c - 1) / 26 {
		s = string(rune('A'+(c-1)%26)) + s
	}
	return s
}

// Line joins the cells of a row.
func (r Row) Line() string {
	out := make([]string, 0, len(r.Cells))
	for _, c := range r.Cells {
		if c.Text != "" {
			out = append(out, c.Text)
		}
	}
	return strings.Join(out, "   ")
}

// Text returns at most n bytes of the whole document as lines.
func (d *Doc) Text(n int) string {
	var b strings.Builder
	for i := range d.Parts {
		for _, r := range d.Parts[i].Rows {
			b.WriteString(r.Line())
			b.WriteByte('\n')
			if n > 0 && b.Len() > n {
				return strings.ToValidUTF8(b.String()[:n], "")
			}
		}
	}
	return b.String()
}

// ErrKind says that this program cannot read such files.
var ErrKind = errors.New("this kind of file cannot be read")

var readers = map[string]func([]byte) (*Doc, error){
	".txt": readText, ".md": readText, ".log": readText, ".eml": readText, ".csv": readCSV, ".tsv": readCSV,
	".xlsx": readXLSX, ".xlsm": readXLSX, ".docx": readDOCX, ".docm": readDOCX, ".pdf": readPDF,
}

// Readable reports whether files with this name can be read.
func Readable(name string) bool { return readers[strings.ToLower(path.Ext(name))] != nil }

// Read understands a file by its ending and checks that the content agrees.
func Read(name string, b []byte) (d *Doc, err error) {
	f := readers[strings.ToLower(path.Ext(name))]
	if f == nil {
		return nil, ErrKind
	}
	if len(b) > Largest {
		return nil, fmt.Errorf("the file is larger than %d MB", Largest>>20)
	}
	defer func() {
		if v := recover(); v != nil {
			d, err = nil, errors.New("the file is damaged")
		}
	}()
	return f(b)
}

// win1252 holds the characters 0x80 to 0x9f of the old Windows encoding.
var win1252 = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

func decode(b []byte) (string, error) {
	switch {
	case len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf:
		b = b[3:]
	case len(b) >= 2 && (b[0] == 0xff && b[1] == 0xfe || b[0] == 0xfe && b[1] == 0xff):
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if b[0] == 0xff {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i+1])|uint16(b[i])<<8)
			}
		}
		return string(utf16.Decode(u)), nil
	}
	if slices.Contains(b, 0) {
		return "", errors.New("this is not a text")
	}
	if utf8.Valid(b) {
		return string(b), nil
	}
	var s strings.Builder
	for _, c := range b {
		if c >= 0x80 && c < 0xa0 {
			s.WriteRune(win1252[c-0x80])
		} else {
			s.WriteRune(rune(c))
		}
	}
	return s.String(), nil
}

var gap = regexp.MustCompile(`\t+| {3,}`)

func cells(line string) []Cell {
	out := []Cell{}
	for i, t := range gap.Split(strings.TrimSpace(line), -1) {
		out = append(out, Cell{Col: i, Text: strings.TrimSpace(t), Kind: Text})
	}
	return out
}

func readText(b []byte) (*Doc, error) {
	s, err := decode(b)
	if err != nil {
		return nil, err
	}
	p := Part{Kind: "text"}
	for i, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			p.Rows = append(p.Rows, Row{i + 1, cells(l)})
		}
	}
	return &Doc{Parts: []Part{p}}, nil
}

func readPDF(b []byte) (*Doc, error) {
	ps, total, err := pdf.Read(b, mostPages)
	if err != nil {
		return nil, errors.New(map[error]string{pdf.ErrEncrypted: "the PDF is protected with a password", pdf.ErrNotPDF: "this is not a PDF"}[err] + map[bool]string{true: "", false: "the PDF is damaged"}[err == pdf.ErrEncrypted || err == pdf.ErrNotPDF])
	}
	d := &Doc{}
	if total > len(ps) {
		d.Notes = append(d.Notes, fmt.Sprintf("only the first %d of %d pages were read", len(ps), total))
	}
	for i := range ps {
		p := Part{Kind: "page", Name: fmt.Sprint(i + 1)}
		ws := ps[i].Upright()
		mid := func(w pdf.Word) float64 { return w.Base() - w.S*.3 }
		slices.SortStableFunc(ws, func(a, b pdf.Word) int { return order(mid(a), mid(b)) })
		for len(ws) > 0 {
			n := 1
			for n < len(ws) && math.Abs(mid(ws[n])-mid(ws[0])) < max(1.5, min(ws[0].S, ws[n].S)*.4) {
				n++
			}
			l := slices.Clone(ws[:n])
			ws = ws[n:]
			slices.SortStableFunc(l, func(a, b pdf.Word) int { return order(a.X, b.X) })
			r := Row{N: len(p.Rows) + 1}
			for k, w := range l {
				if k > 0 && w.X-l[k-1].X-l[k-1].W <= max(3, w.S) {
					r.Cells[len(r.Cells)-1].Text += " " + w.T
				} else {
					r.Cells = append(r.Cells, Cell{Col: len(r.Cells), Text: w.T, Kind: Text})
				}
			}
			p.Rows = append(p.Rows, r)
		}
		if len(p.Rows) == 0 && len(ps[i].Pictures) > 0 {
			d.Notes = append(d.Notes, fmt.Sprintf("page %d is a picture without text", i+1))
		} else if ps[i].Unread {
			d.Notes = append(d.Notes, fmt.Sprintf("page %d has letters that cannot be read", i+1))
		}
		d.Parts = append(d.Parts, p)
	}
	return d, nil
}

func order(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// bounded ends with an error when more comes out than allowed, whatever an archive claims about its size.
type bounded struct {
	r    io.Reader
	left *int64
}

var errBomb = errors.New("the file unpacks to far more than an office file needs, so it was not read")

func (b *bounded) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if *b.left -= int64(n); *b.left < 0 {
		return 0, errBomb
	}
	return n, err
}

// typed gives a cell of a text the kind it seems to have.
func typed(s string) byte {
	if _, ok := value.ParseAmount(s, value.Style{}); ok {
		return Number
	}
	if _, ok := value.ParseDate(s, value.Style{}); ok {
		return Day
	}
	return Text
}
