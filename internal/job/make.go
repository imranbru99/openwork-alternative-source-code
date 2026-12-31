package job

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

func ext(p string) string { _, e := names.Split(path.Base(p)); return e }

// pick decides between all places where a value was found.
func pick(hits []doc.Hit, kind string) Cell {
	if len(hits) == 0 {
		return Cell{Kind: kind, Doubt: "not found"}
	}
	c := Cell{Kind: kind}
	for _, h := range hits {
		o := Cell{Text: h.Text, Unit: h.Unit, Kind: kind, At: h.At, Doubt: h.Doubt}
		if !slices.ContainsFunc(c.Options, func(x Cell) bool { return x.Text == o.Text && x.Unit == o.Unit }) {
			c.Options = append(c.Options, o)
		}
	}
	first := c.Options[0]
	first.Options = c.Options
	if len(c.Options) > 1 {
		first.Doubt = fmt.Sprintf("%d different values stand in the file", len(c.Options))
		if len(first.Options) > 8 {
			first.Options = first.Options[:8]
		}
	} else if first.Options = nil; first.Doubt != "" {
		first.Options = readings(hits[0], kind)
	}
	return first
}

// readings are the two ways in which something like 03/04/2026 or 1.234 can be meant.
func readings(h doc.Hit, kind string) (out []Cell) {
	for _, s := range []value.Style{{Order: "day", Decimal: "."}, {Order: "month", Decimal: ","}} {
		c := Cell{Unit: h.Unit, Kind: kind, At: h.At}
		if kind == doc.Date {
			if d, ok := value.DateAt(h.Raw, s); ok {
				c.Text = d.ISO()
			}
		} else if a, ok := value.ParseAmount(h.Raw, s); ok && kind == doc.Amount {
			c.Text = a.String()
		}
		if c.Text != "" && (len(out) == 0 || out[0].Text != c.Text) {
			out = append(out, c)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

type fact struct{ text, doubt, from string }

func (m *Maker) sort(ctx context.Context, p *Plan, fs []tree.File) error {
	s := p.Job.Sort
	type result struct {
		c     *Change
		left  *tree.Left
		right bool
	}
	out := make([]result, len(fs))
	one := func(i int, f tree.File) {
		r := &out[i]
		leave := func(why string, rest bool) { r.left = &tree.Left{Path: f.Path, Why: why, Rest: rest} }
		if f.Fixed {
			leave("a folder rule says only read", false)
			return
		}
		base := path.Base(f.Path)
		stem, end := names.Split(base)
		trouble := ""
		contents := func() *doc.Doc {
			d, err := m.open(f.Path)
			if err != nil && err != doc.ErrKind {
				trouble = err.Error()
			} else if d != nil && len(d.Notes) > 0 && trouble == "" && d.Text(1) == "" {
				trouble = d.Notes[0]
			}
			return d
		}
		rule, word := -1, ""
		why := ""
		for k, u := range s.Rules {
			why = ""
			if len(u.Name) > 0 && !slices.ContainsFunc(u.Name, func(x string) bool { return names.Match(x, f.Path) }) {
				continue
			}
			if u.Type != "" && TypeOf(f.Path) != u.Type {
				continue
			}
			if u.Older > 0 && m.Now.Sub(time.Unix(0, f.Time)) < time.Duration(u.Older)*24*time.Hour {
				continue
			}
			if len(u.Words) > 0 {
				in := &doc.Doc{Parts: []doc.Part{{Kind: "name", Rows: []doc.Row{{N: 1, Cells: []doc.Cell{{Text: strings.NewReplacer("_", " ").Replace(stem)}}}}}}}
				w, at := in.Has(u.Words)
				if w != "" {
					at = "the name"
				} else if d := contents(); d != nil {
					w, at = d.Has(u.Words)
				}
				if w == "" {
					continue
				}
				word, why = w, "“"+w+"” stands in "+at
			}
			if why == "" {
				switch {
				case len(u.Name) > 0:
					why = "the name fits rule " + fmt.Sprint(k+1)
				case u.Type != "":
					why = "belongs to the " + u.Type
				default:
					why = fmt.Sprintf("not changed for %d days", u.Older)
				}
			}
			rule = k
			break
		}
		to, as := s.Rest, ""
		if rule >= 0 {
			to, as = s.Rules[rule].To, s.Rules[rule].As
		} else if trouble != "" {
			leave("could not be read: "+trouble, true)
			return
		} else if s.Rest == "" {
			leave("no rule fits", true)
			return
		} else {
			why = "no other rule fits"
		}
		known, doubts := map[string]fact{}, []string{}
		get := func(key string) string {
			k := names.Key(key)
			if v, ok := known[k]; ok {
				return v.text
			}
			v := fact{}
			switch k {
			case "name":
				v.text = stem
			case "folder":
				v.text = path.Dir(f.Path)
				if v.text == "." {
					v.text = ""
				}
			case "type":
				v.text = TypeOf(f.Path)
			case "word":
				v.text = word
			case "year", "month", "day", "date":
				d, ok := value.FindDate(strings.ReplaceAll(stem, "_", " "), m.Style)
				from := "the name"
				if !ok || d.Doubt != "" {
					if c := contents(); c != nil {
						if h, found := c.Dates(m.Style); found && (h.Doubt == "" || !ok) {
							t, _ := time.Parse("2006-01-02", h.Text)
							d, ok, from = value.Date{Time: t, Doubt: h.Doubt}, true, h.At
						}
					}
				}
				if !ok {
					d, from = value.Date{Time: time.Unix(0, f.Time)}, "the last change of the file"
				}
				if !slices.Contains(doubts, d.Doubt) && d.Doubt != "" {
					doubts = append(doubts, d.Doubt)
				}
				why += "; date from " + from
				known["year"], known["month"] = fact{text: d.Format("2006")}, fact{text: d.Format("01")}
				known["day"], known["date"] = fact{text: d.Format("02")}, fact{text: d.ISO()}
				return known[k].text
			default:
				for _, x := range s.Fields {
					if names.Key(x.Name) != k {
						continue
					}
					var c Cell
					if d := contents(); d != nil {
						c = pick(d.Find(x.After, x.Kind, m.Style), x.Kind)
					} else {
						c = Cell{Doubt: "the contents cannot be read"}
					}
					if v.text = c.Text; c.Doubt != "" {
						doubts = append(doubts, x.Name+": "+c.Doubt)
					} else {
						why += "; " + x.Name + " from " + c.At
					}
				}
			}
			known[k] = v
			return v.text
		}
		fill := func(s string) string {
			return token.ReplaceAllStringFunc(s, func(t string) string {
				k := t[1 : len(t)-1]
				v := get(k)
				if names.Key(k) == "folder" {
					return v
				}
				return names.Clean(v)
			})
		}
		name := base
		if as != "" {
			if n := names.Clean(fill(as)); n != "" {
				name = names.Fit(n, names.Longest-len(end)) + end
			}
		}
		dir := path.Dir(f.Path)
		if to != "" {
			segs := []string{}
			for _, x := range strings.Split(fill(to), "/") {
				if x = strings.Trim(x, " ."); x != "" {
					segs = append(segs, names.Fit(x, names.Longest))
				}
			}
			dir = strings.Join(segs, "/")
		}
		t := path.Join(dir, name)
		if t == f.Path {
			r.right = true
			return
		}
		if err := names.Check(t); err != nil {
			if path.Base(t) != base || strings.Contains(dir, "\n") || names.Check(base) == nil {
				doubts = append(doubts, err.Error())
			} else if as == "" { // a name that was there before is not this job's business, except on Windows
				why += "; note: " + err.Error()
			}
		}
		r.c = &Change{Do: Move, From: f.Path, To: t, Why: why, Doubt: strings.Join(doubts, "; "), Size: f.Size, Time: f.Time}
	}
	if err := each(ctx, fs, one, func(n int) { m.progress("Reading files", n, len(fs)) }); err != nil {
		return err
	}
	for _, r := range out {
		switch {
		case r.c != nil:
			p.Changes = append(p.Changes, *r.c)
		case r.left != nil:
			p.Left = append(p.Left, *r.left)
		case r.right:
			p.Right++
		}
	}
	return nil
}

var version = regexp.MustCompile(`(?i)[ _.\-]*(?:\((?:\d{1,3}|copy|kopie)\)|\b(?:v|ver|version|rev)[ _.]?\d{1,3}(?:\.\d{1,3})?|\b(?:copy|kopie|copie|copia|old|alt|final|draft|entwurf|neu|new)(?:[ _]?\d{1,2})?)$`)

// root is a name without the endings people give to versions.
func root(stem string) string {
	for range 4 {
		s := strings.ReplaceAll(stem, "_", " ")
		loc := version.FindStringIndex(s)
		if loc == nil || loc[0] == 0 {
			break
		}
		stem = stem[:loc[0]]
	}
	return stem
}

func (m *Maker) doubles(ctx context.Context, p *Plan, fs []tree.File) error {
	d := p.Job.Doubles
	aside := names.Key(d.To) + "/"
	fs = slices.DeleteFunc(fs, func(f tree.File) bool { return strings.HasPrefix(names.Key(f.Path), aside) })
	p.Seen = len(fs)
	sizes := map[int64]int{}
	for _, f := range fs {
		sizes[f.Size]++
	}
	same := []tree.File{}
	empty := 0
	for _, f := range fs {
		if f.Size == 0 {
			empty++
		} else if sizes[f.Size] > 1 {
			same = append(same, f)
		}
	}
	if empty > 1 {
		p.Notes = append(p.Notes, plural(empty, "file is", "files are")+" empty and not counted as doubles.")
	}
	sums, errs := make([]string, len(same)), make([]error, len(same))
	if err := each(ctx, same, func(i int, f tree.File) { sums[i], errs[i] = m.Tree.Sum(ctx, f.Path) }, func(n int) { m.progress("Comparing contents", n, len(same)) }); err != nil {
		return err
	}
	better := func(a, b tree.File) int { // the one that stays comes first
		if a.Fixed != b.Fixed {
			if a.Fixed {
				return -1
			}
			return 1
		}
		switch x := 0; d.Keep {
		case "newest":
			if x = cmp(b.Time, a.Time); x != 0 {
				return x
			}
		case "oldest":
			if x = cmp(a.Time, b.Time); x != 0 {
				return x
			}
		}
		if x := cmp(int64(len(path.Base(a.Path))), int64(len(path.Base(b.Path)))); x != 0 {
			return x
		}
		return strings.Compare(a.Path, b.Path)
	}
	groups, order := map[string][]tree.File{}, []string{}
	for i, f := range same {
		if errs[i] != nil {
			p.Left = append(p.Left, tree.Left{Path: f.Path, Why: "could not be read: " + tree.Reason(errs[i])})
			continue
		}
		if groups[sums[i]] == nil {
			order = append(order, sums[i])
		}
		groups[sums[i]] = append(groups[sums[i]], f)
	}
	gone := map[string]bool{}
	for _, s := range order {
		g := groups[s]
		if len(g) < 2 {
			continue
		}
		slices.SortFunc(g, better)
		for _, f := range g[1:] {
			if f.Fixed {
				p.Left = append(p.Left, tree.Left{Path: f.Path, Why: "has the same contents as “" + g[0].Path + "”, but a folder rule says only read"})
				continue
			}
			gone[f.Path] = true
			p.Changes = append(p.Changes, Change{Do: Move, From: f.Path, To: path.Join(d.To, f.Path), Why: "same contents as “" + g[0].Path + "”", Twin: g[0].Path, Sum: s, Size: f.Size, Time: f.Time})
		}
	}
	if d.Versions {
		groups, order = map[string][]tree.File{}, nil
		for _, f := range fs {
			if gone[f.Path] {
				continue
			}
			stem, end := names.Split(path.Base(f.Path))
			k := names.Key(path.Join(path.Dir(f.Path), root(stem)) + end)
			if groups[k] == nil {
				order = append(order, k)
			}
			groups[k] = append(groups[k], f)
		}
		for _, k := range order {
			g := groups[k]
			if len(g) < 2 {
				continue
			}
			slices.SortFunc(g, func(a, b tree.File) int { return cmp(b.Time, a.Time) })
			for _, f := range g[1:] {
				if !f.Fixed {
					p.Changes = append(p.Changes, Change{Do: Move, From: f.Path, To: path.Join(d.To, f.Path), Why: "“" + g[0].Path + "” was changed later", Doubt: "the name looks like an older version, but the contents differ", Size: f.Size, Time: f.Time})
				}
			}
		}
	}
	return nil
}

func cmp(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// dated fills in the day of today, for names of tables.
func (m *Maker) dated(s string) string {
	return strings.NewReplacer("{date}", m.Now.Format("2006-01-02"), "{year}", m.Now.Format("2006"), "{month}", m.Now.Format("01"), "{day}", m.Now.Format("02")).Replace(s)
}

// Rendered marks a new file whose contents are made from the table of the plan when it is run.
const Rendered = "table"

func (m *Maker) write(p *Plan, out string, replace bool, why string) {
	out = m.dated(out)
	c := Change{Do: Make, To: out, Body: Rendered, Why: why}
	if s, ok := m.list.Taken(out); ok && replace {
		if i := slices.IndexFunc(m.list.Files, func(f tree.File) bool { return f.Path == s }); i >= 0 {
			f := m.list.Files[i]
			c.Do, c.To, c.Size, c.Time = Replace, s, f.Size, f.Time
			c.Why = "replaces the one of last time; the old one is kept"
			if f.Fixed {
				c.Doubt = "a folder rule says only read"
			}
		}
	}
	p.Changes = append(p.Changes, c)
}

// earlier reports files this job wrote itself.
func (m *Maker) earlier(out string) func(tree.File) bool {
	pattern := regexp.MustCompile(`\\\{[a-z]+\\\}`).ReplaceAllString(regexp.QuoteMeta(names.Key(out)), `\d{2,4}(?:-\d\d-\d\d)?`)
	i := strings.LastIndex(pattern, `\.`)
	re := regexp.MustCompile(`^` + pattern[:i] + `(?: \(\d+\))?` + pattern[i:] + `$`)
	return func(f tree.File) bool { return re.MatchString(names.Key(f.Path)) }
}

const mostLines = 200000

func (m *Maker) collect(ctx context.Context, p *Plan, fs []tree.File) error {
	c := p.Job.Collect
	fs = slices.DeleteFunc(fs, m.earlier(c.Out))
	fs = slices.DeleteFunc(fs, func(f tree.File) bool {
		if doc.Readable(f.Path) {
			return false
		}
		p.Left = append(p.Left, tree.Left{Path: f.Path, Why: "this kind of file cannot be read", Rest: true})
		return true
	})
	p.Seen = len(fs)
	t := &Table{Sum: c.Sum, First: "File"}
	p.Table = t
	docs, errs := make([][]Line, len(fs)), make([]string, len(fs))
	notes := make([][]string, len(fs))
	type colset struct{ cols []string }
	heads := make([]colset, len(fs))
	raw := make([][]map[string]Cell, len(fs))
	if err := each(ctx, fs, func(i int, f tree.File) {
		d, err := m.open(f.Path)
		if err != nil {
			errs[i] = err.Error()
			return
		}
		for _, n := range d.Notes {
			notes[i] = append(notes[i], "“"+f.Path+"”: "+n+".")
		}
		if !c.Rows {
			l := Line{File: f.Path}
			for _, x := range c.Fields {
				l.Cells = append(l.Cells, pick(d.Find(x.After, x.Kind, m.Style), x.Kind))
			}
			docs[i] = []Line{l}
			return
		}
		cols, rows := m.rows(d)
		heads[i], raw[i] = colset{cols}, rows
	}, func(n int) { m.progress("Reading files", n, len(fs)) }); err != nil {
		return err
	}
	for i, f := range fs {
		if errs[i] != "" {
			p.Left = append(p.Left, tree.Left{Path: f.Path, Why: "could not be read: " + errs[i], Rest: true})
		}
		p.Notes = append(p.Notes, notes[i]...)
	}
	if !c.Rows {
		for _, x := range c.Fields {
			t.Columns, t.Kinds = append(t.Columns, x.Name), append(t.Kinds, x.Kind)
		}
		for i := range docs {
			for _, l := range docs[i] {
				if !slices.ContainsFunc(l.Cells, func(c Cell) bool { return c.Text != "" }) {
					p.Left = append(p.Left, tree.Left{Path: l.File, Why: "none of the values stands in it", Rest: true})
					continue
				}
				t.Lines = append(t.Lines, l)
			}
		}
	} else {
		keys := []string{}
		if len(c.Columns) > 0 {
			for _, n := range c.Columns {
				keys, t.Columns = append(keys, names.Key(n)), append(t.Columns, n)
			}
		} else {
			for _, h := range heads {
				for _, n := range h.cols {
					if k := names.Key(n); !slices.Contains(keys, k) && len(keys) < 200 {
						keys, t.Columns = append(keys, k), append(t.Columns, n)
					}
				}
			}
		}
		for i, f := range fs {
			if errs[i] == "" && len(raw[i]) == 0 {
				p.Left = append(p.Left, tree.Left{Path: f.Path, Why: "there is no table with a heading in it", Rest: true})
			}
			for _, r := range raw[i] {
				l, any := Line{File: f.Path}, false
				for _, k := range keys {
					l.Cells = append(l.Cells, r[k])
					any = any || r[k].Text != ""
				}
				if any {
					t.Lines = append(t.Lines, l)
				}
			}
			if len(t.Lines) > mostLines {
				return errors.New("the table would have more than 200,000 rows; choose fewer files")
			}
		}
		for k := range keys {
			n, all := map[string]int{}, 0
			for _, l := range t.Lines {
				if l.Cells[k].Text != "" {
					n[l.Cells[k].Kind]++
					all++
				}
			}
			kind := doc.Words
			if all > 0 && n[doc.Amount]*10 >= all*8 {
				kind = doc.Amount
			} else if all > 0 && n[doc.Date]*10 >= all*8 {
				kind = doc.Date
			}
			t.Kinds = append(t.Kinds, kind)
			for i := range t.Lines {
				x := &t.Lines[i].Cells[k]
				if kind != doc.Words && x.Text != "" && x.Kind != kind && x.Doubt == "" {
					x.Doubt = "this is not " + map[string]string{doc.Amount: "a number", doc.Date: "a date"}[kind]
				}
			}
		}
	}
	if len(t.Lines) == 0 {
		p.Notes = append(p.Notes, "Nothing was found, so there is no table to write.")
		return nil
	}
	m.write(p, c.Out, c.Replace, "a table with "+plural(len(t.Lines), "row", "rows"))
	return nil
}

// rows reads all tables of a document. The heading is the first row with at least two texts and as wide as what follows.
func (m *Maker) rows(d *doc.Doc) (cols []string, out []map[string]Cell) {
	for pi := range d.Parts {
		p := &d.Parts[pi]
		if !p.Tabular() {
			continue
		}
		head := -1
		for i, r := range p.Rows[:min(len(p.Rows), 30)] {
			text := 0
			for _, c := range r.Cells {
				if c.Kind == doc.Text {
					text++
				}
			}
			if text >= 2 && text == len(r.Cells) && i+1 < len(p.Rows) && len(p.Rows[i+1].Cells) <= len(r.Cells)+1 {
				head = i
				break
			}
		}
		if head < 0 {
			continue
		}
		name := map[int]string{}
		for _, c := range p.Rows[head].Cells {
			n := plain.Cut(plain.Line(c.Text), 80)
			for k := 2; slices.ContainsFunc(cols, func(x string) bool { return names.Key(x) == names.Key(n) }) && inRow(name, n); k++ {
				n = fmt.Sprintf("%s %d", plain.Cut(plain.Line(c.Text), 80), k)
			}
			name[c.Col] = n
			if !slices.ContainsFunc(cols, func(x string) bool { return names.Key(x) == names.Key(n) }) {
				cols = append(cols, n)
			}
		}
		for _, r := range p.Rows[head+1:] {
			row := map[string]Cell{}
			for _, c := range r.Cells {
				n := name[c.Col]
				if n == "" {
					continue
				}
				x := Cell{Text: c.Text, Kind: doc.Words, At: p.At(r, c.Col), Doubt: c.Doubt}
				st := m.Style
				if p.Kind == "sheet" {
					st.Decimal = "."
				}
				if c.Kind == doc.Number {
					if a, ok := value.ParseAmount(c.Text, st); ok && !code(c.Text) {
						x.Text, x.Unit, x.Kind, x.Doubt = a.String(), a.Unit, doc.Amount, a.Doubt
					}
				} else if c.Kind == doc.Day {
					if a, ok := value.ParseDate(c.Text, m.Style); ok {
						x.Text, x.Kind, x.Doubt = a.ISO(), doc.Date, a.Doubt
					}
				}
				row[names.Key(n)] = x
			}
			if len(row) > 0 {
				out = append(out, row)
			}
		}
	}
	return
}

// code reports numbers that are names: 007 must not become 7.
func code(s string) bool {
	return len(s) > 1 && s[0] == '0' && s[1] >= '0' && s[1] <= '9' || len(s) > 15 && !strings.ContainsAny(s, "., ")
}

func inRow(m map[int]string, n string) bool {
	for _, x := range m {
		if names.Key(x) == names.Key(n) {
			return true
		}
	}
	return false
}

func (m *Maker) one(p string) (string, error) {
	s, ok := m.list.Taken(p)
	if !ok || m.list.IsDir(s) {
		return "", fmt.Errorf("“%s” is not in the folder", p)
	}
	return s, nil
}

func (m *Maker) fill(ctx context.Context, p *Plan) error {
	f := p.Job.Fill
	tp, err := m.one(f.Template)
	if err != nil {
		return err
	}
	b, err := m.Tree.Bytes(tp, doc.Largest)
	if err != nil {
		return fmt.Errorf("the letter cannot be read: %s", tree.Reason(err))
	}
	gaps, err := doc.Gaps(tp, b)
	if err != nil {
		return err
	}
	if len(gaps) == 0 {
		return errors.New("there is nothing to fill in: write the names of columns in double braces into the letter, such as {{Name}}")
	}
	sp, err := m.one(f.Table)
	if err != nil {
		return err
	}
	d, err := m.open(sp)
	if err != nil {
		return fmt.Errorf("the table cannot be read: %w", err)
	}
	cols, rows := m.rows(d)
	if len(rows) == 0 {
		return errors.New("there is no table with a heading in “" + sp + "”")
	}
	if len(rows) > 5000 {
		return errors.New("the table has more than 5,000 rows")
	}
	have := func(n string) bool {
		return slices.ContainsFunc(cols, func(c string) bool { return names.Key(c) == names.Key(n) })
	}
	need := slices.Clone(gaps)
	for _, n := range columns(f.Out) {
		if !have(n) && builtin[n] == "" {
			need = append(need, n)
		}
	}
	for _, n := range need {
		if !have(n) && names.Key(n) != "today" {
			return fmt.Errorf("“%s” is needed, but the table has no such column; it has %s", n, or(cols))
		}
	}
	p.Seen = len(rows)
	all := []string{}
	e := ext(tp)
	for i, r := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if i%50 == 0 {
			m.progress("Writing letters", i, len(rows))
		}
		missing, unsure := []string{}, []string{}
		get := func(n string) string {
			if !have(n) {
				return m.Now.Format("2006-01-02")
			}
			c := r[names.Key(n)]
			if c.Text == "" && !slices.Contains(missing, "“"+n+"” is empty") {
				missing = append(missing, "“"+n+"” is empty")
			}
			if c.Doubt != "" {
				unsure = append(unsure, n+": "+c.Doubt)
			}
			if c.Unit != "" {
				return c.Text + " " + c.Unit
			}
			return c.Text
		}
		body, err := doc.Fill(tp, b, get)
		if err != nil {
			return err
		}
		if f.Together {
			all = append(all, strings.TrimRight(string(body), "\r\n"))
			if len(missing) > 0 {
				p.Notes = append(p.Notes, fmt.Sprintf("Row %d: %s.", i+1, strings.Join(missing, ", ")))
			}
			continue
		}
		to := m.dated(token.ReplaceAllStringFunc(f.Out, func(t string) string {
			if k := t[1 : len(t)-1]; have(k) {
				return names.Clean(get(k))
			}
			return t
		}))
		dir, name := path.Split(to)
		if s, x := names.Split(name); strings.EqualFold(x, e) {
			name = s
		}
		if name = strings.Trim(name, " ."); name == "" {
			name = fmt.Sprintf("Row %d", i+1)
		}
		to = dir + names.Fit(name, names.Longest-len(e)) + e
		if err := names.Check(to); err != nil {
			unsure = append(unsure, err.Error())
		}
		id, err := m.Keep(to, body)
		if err != nil {
			return err
		}
		p.Changes = append(p.Changes, Change{Do: Make, To: to, Body: id, Size: int64(len(body)), Why: fmt.Sprintf("row %d of “%s”", i+1, sp), Doubt: strings.Join(append(missing, unsure...), "; ")})
	}
	if f.Together {
		body := strings.Join(all, "\n\n") + "\n"
		id, err := m.Keep(f.Out, []byte(body))
		if err != nil {
			return err
		}
		p.Changes = append(p.Changes, Change{Do: Make, To: m.dated(f.Out), Body: id, Size: int64(len(body)), Why: plural(len(rows), "row", "rows") + " of “" + sp + "”"})
	}
	return nil
}

func (m *Maker) compare(ctx context.Context, p *Plan, fs []tree.File) error {
	c := p.Job.Compare
	l, okL := m.list.Taken(c.Left)
	r, okR := m.list.Taken(c.Right)
	switch {
	case !okL:
		return fmt.Errorf("“%s” is not in the folder", c.Left)
	case !okR:
		return fmt.Errorf("“%s” is not in the folder", c.Right)
	case m.list.IsDir(l) != m.list.IsDir(r):
		return errors.New("a folder can only be compared with a folder, and a file with a file")
	}
	if !m.list.IsDir(l) {
		p.Seen = 2
		return m.two(p, l, r)
	}
	if strings.HasPrefix(l+"/", r+"/") || strings.HasPrefix(r+"/", l+"/") {
		return errors.New("one of the folders lies inside of the other")
	}
	type side map[string]tree.File
	split := func(dir string) side {
		s := side{}
		for _, f := range fs {
			if x, ok := strings.CutPrefix(f.Path, dir+"/"); ok {
				s[names.Key(x)] = f
			}
		}
		return s
	}
	a, b := split(l), split(r)
	p.Seen = len(a) + len(b)
	need := []tree.File{}
	sizes := map[int64]int{} // only equal sizes can have equal contents
	for k, f := range a {
		if g, ok := b[k]; !ok {
			sizes[f.Size] |= 1
		} else if f.Size == g.Size {
			need = append(need, f, g)
		}
	}
	for k, f := range b {
		if _, ok := a[k]; !ok {
			sizes[f.Size] |= 2
		}
	}
	for k, f := range a {
		if _, ok := b[k]; !ok && sizes[f.Size] == 3 {
			need = append(need, f)
		}
	}
	for k, f := range b {
		if _, ok := a[k]; !ok && sizes[f.Size] == 3 {
			need = append(need, f)
		}
	}
	sums, errs := make([]string, len(need)), make([]error, len(need))
	if err := each(ctx, need, func(i int, f tree.File) { sums[i], errs[i] = m.Tree.Sum(ctx, f.Path) }, func(n int) { m.progress("Comparing contents", n, len(need)) }); err != nil {
		return err
	}
	sum := map[string]string{}
	for i, f := range need {
		if errs[i] != nil {
			p.Left = append(p.Left, tree.Left{Path: f.Path, Why: "could not be read: " + tree.Reason(errs[i])})
		}
		sum[f.Path] = sums[i]
	}
	keys := []string{}
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	elsewhere := map[string][]string{}
	for _, k := range keys {
		if f, ok := b[k]; ok {
			if _, both := a[k]; !both && sum[f.Path] != "" {
				elsewhere[sum[f.Path]] = append(elsewhere[sum[f.Path]], k)
			}
		}
	}
	moved := map[string]bool{}
	when := func(f, g tree.File) string {
		switch {
		case f.Time > g.Time:
			return "different contents; the first was changed later"
		case f.Time < g.Time:
			return "different contents; the second was changed later"
		}
		return "different contents"
	}
	for _, k := range keys {
		f, inA := a[k]
		g, inB := b[k]
		switch {
		case inA && inB:
			if s := sum[f.Path]; f.Size == g.Size && s != "" && s == sum[g.Path] {
				p.Right++
			} else if f.Size == g.Size && (s == "" || sum[g.Path] == "") {
				p.Diffs = append(p.Diffs, Diff{"changed", f.Path, g.Path, "could not be compared"})
			} else {
				p.Diffs = append(p.Diffs, Diff{"changed", f.Path, g.Path, when(f, g)})
			}
		case inA:
			if q := elsewhere[sum[f.Path]]; sum[f.Path] != "" && len(q) > 0 {
				elsewhere[sum[f.Path]] = q[1:]
				moved[q[0]] = true
				p.Diffs = append(p.Diffs, Diff{"moved", f.Path, b[q[0]].Path, "same contents in another place"})
			} else {
				p.Diffs = append(p.Diffs, Diff{"left", f.Path, "", "only in “" + l + "”"})
			}
		}
	}
	for _, k := range keys {
		if g, ok := b[k]; ok && !moved[k] {
			if _, both := a[k]; !both {
				p.Diffs = append(p.Diffs, Diff{"right", "", g.Path, "only in “" + r + "”"})
			}
		}
	}
	m.report(p, c.Out)
	return nil
}

func (m *Maker) two(p *Plan, l, r string) error {
	a, err := m.Tree.Sum(context.Background(), l)
	if err != nil {
		return errors.New("“" + l + "”: " + tree.Reason(err))
	}
	b, err := m.Tree.Sum(context.Background(), r)
	if err != nil {
		return errors.New("“" + r + "”: " + tree.Reason(err))
	}
	if a == b {
		p.Right = 1
		p.Notes = append(p.Notes, "The two files are the same, down to the last byte.")
		return nil
	}
	for i, q := range []string{l, r} {
		d, err := m.open(q)
		if err != nil {
			p.Notes = append(p.Notes, "The files differ, but “"+q+"” cannot be read: "+err.Error()+".")
			p.Diffs = []Diff{{"changed", l, r, "different contents"}}
			p.Texts = [2]string{}
			return nil
		}
		p.Texts[i] = d.Text(2 << 20)
	}
	if p.Texts[0] == p.Texts[1] {
		p.Notes = append(p.Notes, "The files differ, but their text is the same.")
	}
	p.Diffs = []Diff{{"changed", l, r, "different contents"}}
	m.report(p, p.Job.Compare.Out)
	return nil
}

func (m *Maker) report(p *Plan, out string) {
	if out == "" || len(p.Diffs) == 0 {
		return
	}
	t := &Table{Columns: []string{"First", "Second", "Difference"}, Kinds: []string{"text", "text", "text"}, Plain: true}
	for _, d := range p.Diffs {
		t.Lines = append(t.Lines, Line{Cells: []Cell{{Text: d.Left}, {Text: d.Right}, {Text: d.Say}}})
	}
	p.Table = t
	m.write(p, out, false, "a report with "+plural(len(p.Diffs), "difference", "differences"))
}

// Count is a bar in the overview.
type Count struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	Size  int64  `json:"size"`
	Part  int    `json:"part"` // of the largest, in percent
}

// Look is an overview.
type Look struct {
	Files   int         `json:"files"`
	Dirs    int         `json:"dirs"`
	Size    int64       `json:"size"`
	Types   []Count     `json:"types"`
	Years   []Count     `json:"years"`
	Tops    []Count     `json:"tops"`
	Largest []tree.File `json:"largest"`
	Oldest  []tree.File `json:"oldest"`
	Empty   []string    `json:"empty,omitempty"` // folders
	Zero    int         `json:"zero"`
	Doubles int         `json:"doubles"` // files with a size and an ending that come more than once
}

func (m *Maker) overview(p *Plan, fs []tree.File) error {
	k := &Look{Files: len(fs), Dirs: len(m.list.Dirs)}
	types, years, tops, sizes := map[string]*Count{}, map[string]*Count{}, map[string]*Count{}, map[string]int{}
	add := func(m map[string]*Count, n string, s int64) {
		if m[n] == nil {
			m[n] = &Count{Name: n}
		}
		m[n].Files++
		m[n].Size += s
	}
	full := map[string]bool{}
	for _, f := range fs {
		k.Size += f.Size
		add(types, TypeOf(f.Path), f.Size)
		add(years, time.Unix(0, f.Time).Format("2006"), f.Size)
		top, _, in := strings.Cut(f.Path, "/")
		if !in {
			top = "(not in a folder)"
		}
		add(tops, top, f.Size)
		if f.Size == 0 {
			k.Zero++
		} else {
			sizes[fmt.Sprint(f.Size, strings.ToLower(ext(f.Path)))]++
		}
		for d := path.Dir(f.Path); d != "." && !full[d]; d = path.Dir(d) {
			full[d] = true
		}
	}
	for _, l := range m.list.Left {
		for d := path.Dir(l.Path); d != "." && !full[d]; d = path.Dir(d) {
			full[d] = true
		}
	}
	for _, d := range m.list.Dirs {
		if !full[d] {
			k.Empty = append(k.Empty, d)
		}
	}
	for _, n := range sizes {
		if n > 1 {
			k.Doubles += n
		}
	}
	list := func(m map[string]*Count, byName bool) []Count {
		out, most := []Count{}, int64(1)
		for _, c := range m {
			out = append(out, *c)
			most = max(most, c.Size)
		}
		slices.SortFunc(out, func(a, b Count) int {
			if x := cmp(b.Size, a.Size); x != 0 && !byName {
				return x
			}
			if byName {
				return strings.Compare(b.Name, a.Name)
			}
			return strings.Compare(a.Name, b.Name)
		})
		for i := range out {
			out[i].Part = int(out[i].Size * 100 / most)
		}
		return out[:min(len(out), 30)]
	}
	k.Types, k.Years, k.Tops = list(types, false), list(years, true), list(tops, false)
	top := func(less func(a, b tree.File) int) []tree.File {
		x := slices.Clone(fs)
		slices.SortStableFunc(x, less)
		return x[:min(len(x), 15)]
	}
	k.Largest = top(func(a, b tree.File) int { return cmp(b.Size, a.Size) })
	k.Oldest = top(func(a, b tree.File) int { return cmp(a.Time, b.Time) })
	p.Look = k
	if out := p.Job.Overview.Out; out != "" {
		t := &Table{Columns: []string{"File", "Type", "Bytes", "Last change"}, Kinds: []string{"text", "text", "amount", "date"}, Plain: true}
		for _, f := range fs[:min(len(fs), mostLines)] {
			t.Lines = append(t.Lines, Line{Cells: []Cell{{Text: f.Path}, {Text: TypeOf(f.Path)}, {Text: fmt.Sprint(f.Size)}, {Text: time.Unix(0, f.Time).Format("2006-01-02")}}})
		}
		p.Table = t
		m.write(p, out, false, "a list of "+plural(len(t.Lines), "file", "files"))
	}
	return nil
}
