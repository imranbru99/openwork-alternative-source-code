package doc

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

// Kinds of values that can be looked for.
const (
	Word   = "word"   // a number or code without a blank
	Words  = "text"   // the rest of the cell
	Amount = "amount" // a number, perhaps with a currency
	Date   = "date"
)

// Hit is a value with the place where it stands.
type Hit struct {
	Text  string // amounts as 1234.50, dates as 2026-12-31
	Unit  string
	Raw   string // as it is written there
	At    string
	Part  int
	Row   int
	Col   int
	Doubt string
}

// Find looks for what stands after a label, in the same cell, the next one or the one below.
// Every place is returned once.
func (d *Doc) Find(labels []string, kind string, st value.Style) []Hit {
	var out []Hit
	for pi := range d.Parts {
		p := &d.Parts[pi]
		for ri, r := range p.Rows {
			for ci, c := range r.Cells {
				for _, l := range labels {
					rest, first, ok := after(c.Text, l)
					if !ok {
						continue
					}
					hit := func(row Row, c Cell, s string, whole bool) bool {
						st := st
						if p.Kind == "sheet" && c.Kind == Number { // a stored number has no local form
							st.Decimal = "."
						}
						h, ok := take(s, kind, st, whole)
						if !ok {
							return false
						}
						if c.Doubt != "" {
							h.Doubt = c.Doubt
						}
						h.At, h.Part, h.Row, h.Col = p.At(row, c.Col), pi, row.N, c.Col
						out = append(out, h)
						return true
					}
					if rest != "" {
						if first || kind == Amount || kind == Date || strings.HasPrefix(rest, ":") {
							if hit(r, c, strings.TrimLeft(rest, " :.#=\t"), false) {
								break
							}
						}
						if strings.Trim(rest, " :.#=\t") != "" {
							continue
						}
					}
					if ci+1 < len(r.Cells) && hit(r, r.Cells[ci+1], r.Cells[ci+1].Text, true) {
						break
					}
					if ri+1 < len(p.Rows) {
						below := p.Rows[ri+1]
						for k, b := range below.Cells {
							if b.Col == c.Col && (p.Tabular() || k == ci && len(below.Cells) == len(r.Cells)) && hit(below, b, b.Text, true) {
								break
							}
						}
					}
					break
				}
			}
		}
	}
	return out
}

func letter(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

// after returns what follows a label in a text. The label must be a whole word.
func after(s, label string) (rest string, first, ok bool) {
	for from := 0; from < len(s); {
		a, b := plain.Find(s[from:], label)
		if a < 0 {
			return "", false, false
		}
		a, b = a+from, b+from
		prev, _ := utf8.DecodeLastRuneInString(s[:a])
		next, _ := utf8.DecodeRuneInString(s[b:])
		if (a == 0 || !letter(prev)) && (b == len(s) || !letter(next)) {
			return s[b:], strings.TrimSpace(s[:a]) == "", true
		}
		from = b
	}
	return "", false, false
}

func take(s, kind string, st value.Style, whole bool) (Hit, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Hit{}, false
	}
	switch kind {
	case Date:
		d, ok := value.DateAt(s, st)
		return Hit{Text: d.ISOOr(), Raw: d.Raw, Doubt: d.Doubt}, ok
	case Amount:
		if a, ok := value.ParseAmount(s, st); ok {
			return Hit{Text: a.String(), Unit: a.Unit, Raw: s, Doubt: a.Doubt}, true
		}
		if whole && len(strings.Fields(s)) > 3 {
			return Hit{}, false
		}
		// “Total EUR 1 234.50 incl. tax”: the longest beginning that is an amount
		f := strings.Fields(s)
		for n := min(4, len(f)); n > 0; n-- {
			t := strings.TrimRight(strings.Join(f[:n], " "), ".,;")
			if a, ok := value.ParseAmount(t, st); ok {
				return Hit{Text: a.String(), Unit: a.Unit, Raw: t, Doubt: a.Doubt}, true
			}
		}
		return Hit{}, false
	case Word:
		w := strings.Trim(strings.Fields(s)[0], ",;:")
		if w == "" || !strings.ContainsFunc(w, letter) {
			return Hit{}, false
		}
		return Hit{Text: plain.Cut(w, 80), Raw: w}, true
	}
	if !strings.ContainsFunc(s, letter) {
		return Hit{}, false
	}
	return Hit{Text: plain.Cut(s, 200), Raw: s}, true
}

// Dates returns the first date of the document that is not part of a longer number.
func (d *Doc) Dates(st value.Style) (Hit, bool) {
	for pi := range d.Parts {
		p := &d.Parts[pi]
		for _, r := range p.Rows {
			for _, c := range r.Cells {
				if x, ok := value.FindDate(c.Text, st); ok {
					return Hit{Text: x.ISO(), Raw: x.Raw, At: p.At(r, c.Col), Doubt: x.Doubt}, true
				}
			}
		}
	}
	return Hit{}, false
}

// Has reports the first of the words that stands in the document, and where.
func (d *Doc) Has(words []string) (word, at string) {
	for pi := range d.Parts {
		p := &d.Parts[pi]
		for _, r := range p.Rows {
			for _, c := range r.Cells {
				for _, w := range words {
					if _, _, ok := after(c.Text, w); ok {
						return w, p.At(r, c.Col)
					}
				}
			}
		}
	}
	return "", ""
}

// Quote looks for a text in the document and returns its place. Blanks may differ.
func (d *Doc) Quote(s string) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "", false
	}
	for pi := range d.Parts {
		p := &d.Parts[pi]
		for _, r := range p.Rows {
			for _, c := range r.Cells {
				if a, _ := plain.Find(strings.Join(strings.Fields(c.Text), " "), s); a >= 0 {
					return p.At(r, c.Col), true
				}
			}
		}
	}
	return "", false
}
