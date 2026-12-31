package job

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
)

// Blank is an empty job of a kind, for a form.
func Blank(kind string) (Job, bool) {
	j := Job{Kind: kind, Title: Titles[kind]}
	switch kind {
	case "sort":
		j.Sort = &Sort{}
	case "doubles":
		j.Doubles = &Doubles{Keep: "newest", To: "Set aside", Versions: true}
	case "collect":
		j.Collect = &Collect{Sum: true, Out: "Overview.xlsx"}
	case "fill":
		j.Fill = &Fill{}
	case "compare":
		j.Compare = &Compare{}
	case "overview":
		j.Overview = &Overview{}
	default:
		return j, false
	}
	return j, true
}

func commas(s string) []string { return tidy(strings.Split(s, ",")) }

// FromForm reads the fields of the form that belongs to jobs.
func FromForm(f url.Values) Job {
	j, _ := Blank(f.Get("kind"))
	j.Title, j.About, j.Only, j.Not = f.Get("title"), strings.ReplaceAll(f.Get("about"), "\r\n", "\n"), commas(f.Get("only")), commas(f.Get("not"))
	at := func(k string, i int) string {
		if v := f[k]; i < len(v) {
			return strings.TrimSpace(v[i])
		}
		return ""
	}
	fs := []Field{}
	for i := range f["fname"] {
		if x := (Field{at("fname", i), commas(at("fafter", i)), at("fkind", i)}); x.Name != "" || len(x.After) > 0 {
			fs = append(fs, x)
		}
	}
	for i := range f["qkey"] {
		if q := (Question{Key: at("qkey", i), Text: at("qtext", i), Kind: at("qkind", i)}); q.Key != "" || q.Text != "" {
			j.Questions = append(j.Questions, q)
		}
	}
	on := func(k string) bool { return f.Get(k) == "1" }
	switch {
	case j.Sort != nil:
		*j.Sort = Sort{Fields: fs, Rules: []Rule{}, Rest: f.Get("rest"), Tidy: on("tidy")}
		for i := range f["rto"] {
			r := Rule{Name: commas(at("rname", i)), Words: commas(at("rwords", i)), Type: at("rtype", i), To: at("rto", i), As: at("ras", i)}
			if s := at("rolder", i); s != "" {
				n, err := strconv.Atoi(s)
				if err != nil {
					n = -1
				}
				r.Older = n
			}
			if len(r.Name)+len(r.Words)+r.Older != 0 || r.Type+r.To+r.As != "" {
				j.Sort.Rules = append(j.Sort.Rules, r)
			}
		}
	case j.Doubles != nil:
		*j.Doubles = Doubles{Versions: on("versions"), Keep: f.Get("keep"), To: f.Get("to")}
	case j.Collect != nil:
		*j.Collect = Collect{Rows: f.Get("mode") == "rows", Fields: fs, Columns: commas(f.Get("columns")), Sum: on("sum"), Replace: on("replace"), Out: f.Get("out")}
	case j.Fill != nil:
		*j.Fill = Fill{Template: f.Get("template"), Table: f.Get("table"), Out: f.Get("out"), Together: on("together")}
	case j.Compare != nil:
		*j.Compare = Compare{Left: f.Get("left"), Right: f.Get("right"), Out: f.Get("out")}
	case j.Overview != nil:
		*j.Overview = Overview{Out: f.Get("out")}
	}
	return j
}

// The following methods fill in the form.

// List writes a list with commas.
func (j Job) List(k string) string {
	switch {
	case k == "only":
		return strings.Join(j.Only, ", ")
	case k == "not":
		return strings.Join(j.Not, ", ")
	case j.Collect != nil:
		return strings.Join(j.Collect.Columns, ", ")
	}
	return ""
}

// List writes a list with commas.
func (r Rule) List(k string) string {
	if k == "name" {
		return strings.Join(r.Name, ", ")
	}
	return strings.Join(r.Words, ", ")
}

// List writes the words in front of a value with commas.
func (f Field) List() string { return strings.Join(f.After, ", ") }

// Kinds are the possible kinds of a value.
func (Field) Kinds() [][2]string {
	return [][2]string{{doc.Word, "word or number"}, {doc.Words, "text"}, {doc.Amount, "amount"}, {doc.Date, "date"}}
}

// PadRules returns the rules with an empty one at the end.
func (j Job) PadRules() []Rule { return append(append([]Rule{}, j.Sort.Rules...), Rule{}) }

// PadFields returns the values with an empty one at the end.
func (j Job) PadFields() []Field {
	fs := []Field{}
	if j.Sort != nil {
		fs = append(fs, j.Sort.Fields...)
	} else if j.Collect != nil {
		fs = append(fs, j.Collect.Fields...)
	}
	return append(fs, Field{})
}

// PadQuestions returns the questions with an empty one at the end.
func (j Job) PadQuestions() []Question {
	return append(append([]Question{}, j.Questions...), Question{})
}

// TypeNames are the groups of endings.
func (Job) TypeNames() []string { return TypeNames }

// Tokens are what can stand in braces.
func (Job) Tokens() [][2]string { return Tokens() }
