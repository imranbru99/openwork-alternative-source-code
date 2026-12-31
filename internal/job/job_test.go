package job

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

var day = time.Date(2025, 3, 14, 12, 0, 0, 0, time.UTC)

type kept map[string][]byte

func plan(t *testing.T, files map[string]string, j Job, rules ...tree.Rule) (*Plan, kept, error) {
	t.Helper()
	d := t.TempDir()
	i := 0
	keys := []string{}
	for p := range files {
		keys = append(keys, p)
	}
	slices.Sort(keys)
	for _, p := range keys {
		f := filepath.Join(d, p)
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(files[p]), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, day.Add(time.Duration(i)*time.Hour*24), day.Add(time.Duration(i)*time.Hour*24))
		i++
	}
	tr, err := tree.Open(d, rules)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	k := kept{}
	m := &Maker{Tree: tr, Now: time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC), Keep: func(n string, b []byte) (string, error) {
		id := fmt.Sprint(len(k) + 1)
		k[id] = b
		return id, nil
	}}
	p, err := m.Plan(context.Background(), j)
	return p, k, err
}

func told(p *Plan) string {
	out := []string{}
	for _, c := range p.Changes {
		s := c.From + ">" + c.To
		if !c.On {
			s += "?"
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

func sorts(rules []Rule, fs ...Field) Job {
	return Job{Kind: "sort", Title: "T", Sort: &Sort{Rules: rules, Fields: fs}}
}

func TestSortByContents(t *testing.T) {
	files := map[string]string{
		"scan1.txt":          "ACME Ltd\nInvoice no: A/17\nDate: 2026-02-03\nTotal: 10.00\n",
		"scan2.txt":          "Invoice no: B-4\nDate: 04/03/2026\n",
		"scan3.txt":          "Invoice\nno number here, dated 5 May 2026\n",
		"Offer_20260101.txt": "nothing",
		"photo.jpg":          "x",
		"right/keep.txt":     "x",
	}
	j := sorts([]Rule{{Words: []string{"invoice"}, To: "Invoices/{year}", As: "{date} {Number}"}, {Name: []string{"offer*"}, To: "Offers/{year}-{month}"}, {Type: "pictures", To: "Pictures"}, {Name: []string{"keep.txt"}, To: "Right"}},
		Field{"Number", []string{"Invoice no"}, doc.Word})
	p, _, err := plan(t, files, j)
	if err != nil {
		t.Fatal(err)
	}
	want := "Offer_20260101.txt>Offers/2026-01/Offer_20260101.txt | photo.jpg>Pictures/photo.jpg | scan1.txt>Invoices/2026/2026-02-03 A-17.txt | scan2.txt>Invoices/2026/2026-03-04 B-4.txt? | scan3.txt>Invoices/2026/2026-05-05.txt?"
	if told(p) != want {
		t.Errorf("%s\n%s", told(p), want)
	}
	if p.Right != 1 { // “Right” and “right” are one folder
		t.Error("right:", p.Right)
	}
	if !strings.Contains(p.Changes[3].Doubt, "can be a day in") || !strings.Contains(p.Changes[4].Doubt, "Number: not found") || !strings.Contains(p.Changes[2].Why, "Number from line 2") {
		t.Errorf("%+v", p.Changes)
	}
}

func TestEqualNames(t *testing.T) {
	p, _, err := plan(t, map[string]string{"a/x.txt": "1", "b/X.txt": "2", "c/x.txt": "3", "all/x.txt": "4", "all/x (2).txt": "5"}, sorts([]Rule{{Type: "documents", To: "all"}}))
	if err != nil || told(p) != "a/x.txt>all/x (3).txt | b/X.txt>all/X (4).txt | c/x.txt>all/x (5).txt" {
		t.Error(told(p), err)
	}
	// a second time there is nothing to do, although the names have numbers
	j := sorts([]Rule{{Type: "documents", To: "all", As: "same"}})
	p, _, _ = plan(t, map[string]string{"all/same.txt": "1", "all/same (2).txt": "2"}, j)
	if len(p.Changes) != 0 || p.Right != 2 {
		t.Error(told(p), p.Right)
	}
	// names go around in a circle
	p, _, _ = plan(t, map[string]string{"1/f": "", "2/f": ""}, sorts([]Rule{{Name: []string{"1/f"}, To: "2"}, {Name: []string{"2/f"}, To: "1"}}))
	if told(p) != "1/f>2/f | 2/f>1/f" {
		t.Error(told(p))
	}
	// a file stands where a folder is needed
	p, _, _ = plan(t, map[string]string{"docs": "x", "a.txt": "1"}, sorts([]Rule{{Name: []string{"*.txt"}, To: "Docs"}}))
	if told(p) != "a.txt>Docs/a.txt?" {
		t.Error(told(p))
	}
}

func TestNoWayOut(t *testing.T) {
	long := strings.Repeat("very long ", 60)
	p, _, err := plan(t, map[string]string{"a.txt": "Client: ../../../etc\nNo: x", "b.txt": "Client: CON\nNo: x", "c.txt": "Client: " + long + "\nNo: x", "d.txt": "Client: /abs/..\nNo: x", "e.txt": "Client: x\u202egpj.exe\nNo: x"},
		sorts([]Rule{{Type: "documents", To: "Clients/{Client}"}}, Field{"Client", []string{"Client"}, doc.Words}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range p.Changes {
		if c.On && (!strings.HasPrefix(c.To, "Clients/") || strings.Contains(c.To+"/", "/../") || strings.Count(c.To, "/") != 2 || strings.Contains(c.To, "\u202e")) {
			t.Errorf("%+v", c)
		}
		if strings.Contains(c.To, "CON") && c.On {
			t.Error("a folder named CON")
		}
	}
	for _, to := range []string{"../x", "/x", "a/../../b", "~/x", `C:\x`, "a//b"} {
		j := sorts([]Rule{{Type: "documents", To: to}})
		if err := j.Check(); err == nil && !strings.HasPrefix(to, "/") {
			t.Errorf("%q was accepted", to)
		}
	}
}

func TestRulesOfTheFolder(t *testing.T) {
	p, _, err := plan(t, map[string]string{"a.txt": "", "fixed/b.txt": "", "never/c.txt": ""}, sorts([]Rule{{Type: "documents", To: "never/in"}}), tree.Rule{Match: "never", Say: "never"}, tree.Rule{Match: "fixed", Say: "read"})
	if err != nil || told(p) != "a.txt>never/in/a.txt?" {
		t.Error(told(p), err)
	}
	if len(p.Left) != 2 {
		t.Errorf("%+v", p.Left)
	}
}

func TestDoubles(t *testing.T) {
	files := map[string]string{"a.txt": "same", "b/a copy.txt": "same", "c.txt": "same", "d.txt": "else", "Report.docx": "1", "Report v2.docx": "2", "Report_final.docx": "3", "e1": "", "e2": "", "Set aside/old.txt": "same"}
	j := Job{Kind: "doubles", Title: "T", Doubles: &Doubles{Versions: true, Keep: "oldest"}}
	p, _, err := plan(t, files, j, tree.Rule{Match: "c.txt", Say: "read"})
	if err != nil {
		t.Fatal(err)
	}
	if told(p) != "a.txt>Set aside/a.txt | b/a copy.txt>Set aside/b/a copy.txt | Report.docx>Set aside/Report.docx? | Report v2.docx>Set aside/Report v2.docx?" {
		t.Error(told(p))
	}
	if p.Changes[0].Twin != "c.txt" || p.Changes[0].Sum == "" || len(p.Notes) != 1 {
		t.Errorf("%+v %v", p.Changes[0], p.Notes)
	}
	for in, want := range map[string]string{"Report v2": "Report", "Report_final_2": "Report", "a (3)": "a", "a - Copy": "a", "v2": "v2", "Interview": "Interview", "May 2026": "May 2026", "Threshold": "Threshold"} {
		if got := root(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestCollect(t *testing.T) {
	j := Job{Kind: "collect", Title: "T", Collect: &Collect{Sum: true, Out: "sum.xlsx", Replace: true, Fields: []Field{{"Number", []string{"Invoice no"}, doc.Word}, {"Total", []string{"Total"}, doc.Amount}, {"Day", []string{"Date"}, doc.Date}}}}
	files := map[string]string{"a.txt": "Invoice no: 1\nTotal: 0,10 EUR\nDate: 3.2.2026\n", "b.csv": "Invoice no;2\nTotal;0,20 EUR\n", "c.txt": "Total 5\nTotal 6\n", "d.txt": "hello", "sum.xlsx": "from last time", "p.png": "x"}
	p, _, err := plan(t, files, j)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Table.Lines)
	if len(p.Table.Lines) != 3 || p.Table.Lines[2].Cells[1].Doubt == "" || len(p.Table.Lines[2].Cells[1].Options) != 2 || p.Table.Lines[1].Cells[2].Doubt != "not found" || p.Table.Lines[0].Cells[2].Text != "2026-02-03" {
		t.Error(string(b))
	}
	if len(p.Changes) != 1 || p.Changes[0].Do != Replace || p.Changes[0].Size != 14 || len(p.Left) != 2 {
		t.Errorf("%+v %+v", p.Changes, p.Left)
	}
	if s, why := p.Table.Sums(); s[1] != "" || !strings.Contains(why[1], "currencies") {
		t.Error(s, why)
	}
	p.Table.Lines = p.Table.Lines[:2]
	x, err := p.Table.Render("out/sum.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	d, err := doc.Read("x.xlsx", x)
	if err != nil || len(d.Parts) != 2 {
		t.Fatal(err, d)
	}
	if got := d.Parts[0].Rows[3].Line(); got != "Sum   0.3   EUR" {
		t.Error(got)
	}
	if got := d.Parts[1].Rows[2].Line(); got != "a.txt   Total   0.10   line 2" {
		t.Error(got)
	}
}

func TestCollectRows(t *testing.T) {
	j := Job{Kind: "collect", Title: "T", Collect: &Collect{Rows: true, Out: "all.csv"}}
	p, _, err := plan(t, map[string]string{"a.csv": "Export of May\nCode;Amount\n007;1.234,50\n008;x\n", "b.csv": "amount,Note\n2.5,=cmd()\n3,ok\n4,ok\n5,ok\n6,ok\n7,ok\n8,ok\n", "c.txt": "no table"}, j)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(p.Table.Columns, ",") != "Code,Amount,Note" || p.Table.Kinds[1] != doc.Amount || p.Table.Lines[0].Cells[0].Text != "007" || p.Table.Lines[0].Cells[1].Text != "1234.50" {
		t.Errorf("%+v", p.Table)
	}
	if p.Table.Lines[1].Cells[1].Doubt == "" || p.Table.Lines[2].Cells[2].Doubt == "" {
		t.Errorf("no doubt about a text among numbers or a formula: %+v", p.Table.Lines[:3])
	}
	b, _ := p.Table.Render("all.csv")
	if !strings.Contains(string(b), "'=cmd()") {
		t.Error("a formula went into the table")
	}
	j.Collect.Columns = []string{"AMOUNT"}
	p, _, _ = plan(t, map[string]string{"a.csv": "Code;Amount\n1;2\n"}, j)
	if len(p.Table.Columns) != 1 || p.Table.Lines[0].Cells[0].Text != "2" {
		t.Errorf("%+v", p.Table)
	}
}

func TestFill(t *testing.T) {
	files := map[string]string{"letter.txt": "Dear {{Name}}, {{today}}\n", "people.csv": "Name,City\nAda/Bo,Graz\nCy,\nCy,Linz\n"}
	j := Job{Kind: "fill", Title: "T", Fill: &Fill{Template: "letter.txt", Table: "people.csv", Out: "Out/{Name} {City}"}}
	p, k, err := plan(t, files, j)
	if err != nil {
		t.Fatal(err)
	}
	if told(p) != ">Out/Ada-Bo Graz.txt | >Out/Cy.txt? | >Out/Cy Linz.txt" || string(k["1"]) != "Dear Ada/Bo, 2026-05-06\n" {
		t.Error(told(p), k)
	}
	j.Fill.Together, j.Fill.Out = true, "all.txt"
	p, k, err = plan(t, files, j)
	if err != nil || len(p.Changes) != 1 || strings.Count(string(k["1"]), "Dear") != 3 {
		t.Error(err, k)
	}
	files["letter.txt"] = "{{Street}}"
	if _, _, err = plan(t, files, j); err == nil || !strings.Contains(err.Error(), "no such column") {
		t.Error(err)
	}
}

func TestCompare(t *testing.T) {
	j := Job{Kind: "compare", Title: "T", Compare: &Compare{Left: "a", Right: "b", Out: "r.csv"}}
	p, _, err := plan(t, map[string]string{"a/same": "1", "b/SAME": "1", "a/x": "old", "b/x": "new", "a/only": "o", "b/new": "nn", "a/m": "moved!", "b/sub/m2": "moved!"}, j)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, d := range p.Diffs {
		got += d.What + ":" + d.Left + ":" + d.Right + " "
	}
	if got != "moved:a/m:b/sub/m2 left:a/only: changed:a/x:b/x right::b/new " || p.Right != 1 || len(p.Changes) != 1 {
		t.Error(got, p.Right, told(p))
	}
	j.Compare = &Compare{Left: "1.txt", Right: "2.csv"}
	p, _, err = plan(t, map[string]string{"1.txt": "a\nb", "2.csv": "a\nc"}, j)
	if err != nil || p.Texts[0] != "a\nb\n" || p.Texts[1] != "a\nc\n" {
		t.Error(err, p.Texts)
	}
}

func TestOverview(t *testing.T) {
	p, _, err := plan(t, map[string]string{"a.pdf": "12345", "x/b.jpg": "12345", "x/c.pdf": "54321", "e": ""}, Job{Kind: "overview", Title: "T", Overview: &Overview{Out: "list {date}.csv"}})
	if err != nil || p.Look.Files != 4 || p.Look.Size != 15 || p.Look.Types[0].Name != "documents" || p.Look.Doubles != 2 || p.Look.Zero != 1 || p.Changes[0].To != "list 2026-05-06.csv" {
		t.Errorf("%v %+v %s", err, p.Look, told(p))
	}
}

func TestQuestions(t *testing.T) {
	j := sorts([]Rule{{Words: []string{"{?Client}"}, To: "{?Client}/{year}"}})
	if j.Check() == nil {
		t.Fatal("a question that does not exist was accepted")
	}
	j.Questions = []Question{{Key: "Client", Text: "Which client?"}}
	if err := j.Check(); err != nil {
		t.Fatal(err)
	}
	c, err := j.With(map[string]string{"Client": "A/B: Co."})
	if err != nil || c.Sort.Rules[0].To != "A-B- Co/{year}" || c.Sort.Rules[0].Words[0] != "A/B: Co." || j.Sort.Rules[0].To != "{?Client}/{year}" {
		t.Errorf("%v %+v", err, c.Sort)
	}
	for _, a := range []string{"", "{name}", "*", "..", "a\nb", "CON"} {
		if _, err := j.With(map[string]string{"Client": a}); err == nil {
			t.Errorf("the answer %q was accepted", a)
		}
	}
	j.Questions[0].Kind = "place"
	if _, err := j.With(map[string]string{"Client": "../x"}); err == nil {
		t.Error("an answer led out of the folder")
	}
}

func TestRead(t *testing.T) {
	good := `{"kind":"overview","title":"T","overview":{}}`
	if _, err := Read([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"", "[]", good + good, `{"kind":"overview","title":"T","overview":{},"run":"rm"}`, `{"kind":"sort","title":"T","overview":{}}`, `{"kind":"overview","title":"","overview":{}}`, `{"kind":"overview","title":"T","overview":{},"sort":{"rules":[]}}`, `{"kind":"x","title":"T"}`} {
		if _, err := Read([]byte(b)); err == nil {
			t.Errorf("%s was accepted", b)
		}
	}
	for _, k := range Kinds {
		if Titles[k] == "" {
			t.Error(k)
		}
	}
}

func TestManyFiles(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	d := t.TempDir()
	const n = 50000
	for i := range n {
		if i%500 == 0 {
			if err := os.MkdirAll(filepath.Join(d, fmt.Sprint(i/500)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(d, fmt.Sprint(i/500), fmt.Sprintf("Scan %d.pdf", i%500)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 50000 { // the other half
		if err := os.WriteFile(filepath.Join(d, fmt.Sprint(i/500), fmt.Sprintf("Note %d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tr, err := tree.Open(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	j := sorts([]Rule{{Name: []string{"*.pdf"}, To: "All/{type}"}, {Name: []string{"*.txt"}, To: "All/Notes"}})
	began := time.Now()
	p, err := (&Maker{Tree: tr, Style: value.Style{}, Now: time.Now()}).Plan(context.Background(), j)
	if err != nil || len(p.Changes) != 100000 {
		t.Fatal(err, len(p.Changes))
	}
	seen := map[string]bool{}
	for _, c := range p.Changes {
		if k := strings.ToLower(c.To); seen[k] {
			t.Fatal("twice: " + c.To)
		} else {
			seen[k] = true
		}
	}
	t.Logf("100,000 files planned in %v", time.Since(began).Round(time.Millisecond))
}

func TestForm(t *testing.T) {
	f := map[string][]string{"kind": {"sort"}, "title": {"T"}, "only": {"*.pdf, x/** ,"}, "rname": {"a*", "", ""}, "rwords": {"", "bill, invoice", ""}, "rtype": {"", "documents", ""}, "rolder": {"", "30", ""}, "rto": {"A", "B/{Client}", ""}, "ras": {"", "{date}", ""}, "fname": {"Client", ""}, "fafter": {"Customer, To", ""}, "fkind": {"text", "word"}, "tidy": {"1"}, "qkey": {""}, "qtext": {""}, "qkind": {"text"}}
	j := FromForm(f)
	if err := j.Check(); err != nil || len(j.Only) != 2 || len(j.Sort.Rules) != 2 || j.Sort.Rules[1].Older != 30 || len(j.Sort.Fields) != 1 || len(j.Sort.Fields[0].After) != 2 || len(j.Questions) != 0 || !j.Sort.Tidy {
		t.Errorf("%v %+v %+v", err, j, j.Sort)
	}
	f["rolder"][1] = "soon"
	j = FromForm(f)
	if j.Check() == nil {
		t.Error("“soon” was taken for a number of days")
	}
	for _, k := range Kinds {
		if j, ok := Blank(k); !ok || j.Title == "" || len(j.PadQuestions()) != 1 {
			t.Error(k)
		}
	}
}
