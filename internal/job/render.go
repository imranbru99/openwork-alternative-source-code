package job

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

var cellKind = map[string]byte{doc.Amount: doc.Number, doc.Date: doc.Day}

// Sums adds up the columns with amounts. A column with several currencies, or with a value that is no number, has no sum.
func (t *Table) Sums() (sums []string, why []string) {
	sums, why = make([]string, len(t.Columns)), make([]string, len(t.Columns))
	for k := range t.Columns {
		if t.Kinds[k] != doc.Amount {
			continue
		}
		s, unit, seen := value.Zero(), "", false
		for _, l := range t.Lines {
			c := l.Cells[k]
			if c.Text == "" {
				continue
			}
			d, ok := value.Plain(c.Text)
			switch {
			case !ok:
				why[k] = "not added up: “" + c.Text + "” is not a number"
			case seen && c.Unit != unit:
				why[k] = "not added up: different currencies"
			}
			unit, seen = c.Unit, true
			s = s.Add(d)
		}
		if why[k] == "" && seen {
			sums[k] = s.String()
		}
	}
	return
}

func (t *Table) units(k int) bool {
	return t.Kinds[k] == doc.Amount && slices.ContainsFunc(t.Lines, func(l Line) bool { return l.Cells[k].Unit != "" })
}

func link(from, to string) string {
	r, err := filepath.Rel(filepath.FromSlash(path.Dir(from)), filepath.FromSlash(to))
	if err != nil {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(r), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// Render writes the table of a plan as the contents of the file “to”.
func (t *Table) Render(to string) ([]byte, error) {
	rows, places := [][]doc.Out{{}}, [][]doc.Out{{{Text: "File"}, {Text: "Column"}, {Text: "Value"}, {Text: "Place"}, {Text: "Note"}}}
	if t.First != "" {
		rows[0] = append(rows[0], doc.Out{Text: t.First})
	}
	for k, c := range t.Columns {
		rows[0] = append(rows[0], doc.Out{Text: c})
		if t.units(k) {
			rows[0] = append(rows[0], doc.Out{Text: c + " unit"})
		}
	}
	for _, l := range t.Lines {
		r := []doc.Out{}
		if t.First != "" {
			r = append(r, doc.Out{Text: l.File, Link: link(to, l.File)})
		}
		for k, c := range l.Cells {
			kind := byte(doc.Text)
			if cellKind[t.Kinds[k]] == doc.Number {
				if _, ok := value.Plain(c.Text); ok {
					kind = doc.Number
				}
			} else if cellKind[t.Kinds[k]] == doc.Day {
				kind = doc.Day
			}
			r = append(r, doc.Out{Text: c.Text, Kind: kind, Mark: c.Doubt != ""})
			if t.units(k) {
				r = append(r, doc.Out{Text: c.Unit})
			}
			if !t.Plain && (c.At != "" || c.Doubt != "") && len(places) < 500000 {
				places = append(places, []doc.Out{{Text: l.File}, {Text: t.Columns[k]}, {Text: c.Text}, {Text: c.At}, {Text: c.Doubt, Mark: c.Doubt != ""}})
			}
		}
		rows = append(rows, r)
	}
	if t.Sum {
		sums, why := t.Sums()
		r := []doc.Out{}
		if t.First != "" {
			r = append(r, doc.Out{Text: "Sum", Bold: true})
		}
		for k := range t.Columns {
			switch {
			case sums[k] != "":
				r = append(r, doc.Out{Text: sums[k], Kind: doc.Number, Sum: true})
			default:
				r = append(r, doc.Out{Text: why[k]})
			}
			if t.units(k) {
				u := ""
				if sums[k] != "" {
					for _, l := range t.Lines {
						if l.Cells[k].Text != "" {
							u = l.Cells[k].Unit
							break
						}
					}
				}
				r = append(r, doc.Out{Text: u})
			}
		}
		rows = append(rows, r)
	}
	if strings.EqualFold(path.Ext(to), ".csv") {
		return doc.WriteCSV(rows)
	}
	if len(rows) > 1<<20 {
		return nil, fmt.Errorf("an Excel sheet has room for %d rows", 1<<20)
	}
	sheets := []doc.OutSheet{{Name: "Table", Rows: rows}}
	if !t.Plain && len(places) > 1 {
		sheets = append(sheets, doc.OutSheet{Name: "Places", Rows: places})
	}
	return doc.WriteXLSX(sheets)
}
