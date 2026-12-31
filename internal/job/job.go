// Package job describes what can be done with a folder and works out a plan:
// a list of single changes, each with its reason. Making a plan never changes anything.
package job

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

// Kinds of jobs, in the order in which they are offered.
var Kinds = []string{"sort", "doubles", "collect", "fill", "compare", "overview"}

// Titles name the kinds.
var Titles = map[string]string{
	"sort": "Sort and rename", "doubles": "Set doubles aside", "collect": "Collect values into a table",
	"fill": "Fill in a letter from a table", "compare": "Compare", "overview": "Look over the folder",
}

// Question is asked each time a recipe is started. {?Key} stands for the answer.
type Question struct {
	Key     string `json:"key"`
	Text    string `json:"text"`
	Kind    string `json:"kind,omitempty"` // text, date or place
	Default string `json:"default,omitempty"`
}

// Field is a value to look for in the contents of a file.
type Field struct {
	Name  string   `json:"name"`
	After []string `json:"after"` // the words in front of it
	Kind  string   `json:"kind"`  // word, text, amount or date
}

// Rule sorts the files it fits. All conditions that are given must hold.
type Rule struct {
	Name  []string `json:"name,omitempty"`  // patterns, one of them fits
	Words []string `json:"words,omitempty"` // one of them stands in the name or the contents
	Type  string   `json:"type,omitempty"`  // one of Types
	Older int      `json:"older,omitempty"` // days since the last change
	To    string   `json:"to"`              // folder, empty for the one it is in
	As    string   `json:"as,omitempty"`    // name without ending, empty to keep it
}

// Sort is the first kind.
type Sort struct {
	Fields []Field `json:"fields,omitempty"`
	Rules  []Rule  `json:"rules"`
	Rest   string  `json:"rest,omitempty"` // folder for what no rule fits
	Tidy   bool    `json:"tidy,omitempty"` // remove folders that become empty
}

// Doubles finds the same contents, and names that look like versions of one file.
type Doubles struct {
	Versions bool   `json:"versions,omitempty"`
	Keep     string `json:"keep"` // newest, oldest or shortest name
	To       string `json:"to"`
}

// Collect makes one table out of many files.
type Collect struct {
	Rows    bool     `json:"rows,omitempty"` // take over whole rows of tables with a heading
	Fields  []Field  `json:"fields,omitempty"`
	Columns []string `json:"columns,omitempty"` // for rows: only these
	Sum     bool     `json:"sum,omitempty"`
	Out     string   `json:"out"`
	Replace bool     `json:"replace,omitempty"` // replace the table of last time and keep the old one
}

// Fill makes letters.
type Fill struct {
	Template string `json:"template"`
	Table    string `json:"table"`
	Out      string `json:"out"` // with {Column}
	Together bool   `json:"together,omitempty"`
}

// Compare compares two folders or two files.
type Compare struct {
	Left  string `json:"left"`
	Right string `json:"right"`
	Out   string `json:"out,omitempty"`
}

// Overview counts.
type Overview struct {
	Out string `json:"out,omitempty"`
}

// Job is one piece of work, also in the form in which it is shared.
type Job struct {
	Kind      string     `json:"kind"`
	Title     string     `json:"title"`
	About     string     `json:"about,omitempty"`
	Only      []string   `json:"only,omitempty"` // patterns
	Not       []string   `json:"not,omitempty"`
	Questions []Question `json:"questions,omitempty"`
	Sort      *Sort      `json:"sort,omitempty"`
	Doubles   *Doubles   `json:"doubles,omitempty"`
	Collect   *Collect   `json:"collect,omitempty"`
	Fill      *Fill      `json:"fill,omitempty"`
	Compare   *Compare   `json:"compare,omitempty"`
	Overview  *Overview  `json:"overview,omitempty"`
}

// Types are groups of endings.
var Types = map[string][]string{
	"documents":     {".pdf", ".docx", ".docm", ".doc", ".odt", ".rtf", ".txt", ".md", ".pages"},
	"tables":        {".xlsx", ".xlsm", ".xls", ".ods", ".csv", ".tsv", ".numbers"},
	"presentations": {".pptx", ".ppt", ".odp", ".key"},
	"pictures":      {".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".tif", ".tiff", ".bmp", ".svg", ".raw", ".dng", ".cr2", ".nef"},
	"sound":         {".mp3", ".m4a", ".wav", ".flac", ".ogg", ".aac", ".wma"},
	"films":         {".mp4", ".mov", ".avi", ".mkv", ".webm", ".m4v", ".wmv"},
	"archives":      {".zip", ".rar", ".7z", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".iso", ".dmg"},
	"programs":      {".exe", ".msi", ".deb", ".rpm", ".pkg", ".sh", ".bat", ".cmd", ".js", ".jar", ".apk"},
}

// TypeNames are the groups in a fixed order.
var TypeNames = []string{"documents", "tables", "presentations", "pictures", "sound", "films", "archives", "programs"}

// TypeOf returns the group of a file, or “other”.
func TypeOf(p string) string {
	e := strings.ToLower(path.Ext(p))
	for _, t := range TypeNames {
		if slices.Contains(Types[t], e) {
			return t
		}
	}
	return "other"
}

var builtin = map[string]string{
	"year": "year of the document", "month": "its month, 01 to 12", "day": "its day", "date": "its whole date, 2026-12-31",
	"name": "the name so far, without ending", "folder": "the folder it is in", "type": "documents, tables, pictures and so on", "word": "the word of the rule that was found",
}

// Tokens lists what can stand in braces.
func Tokens() [][2]string {
	out := [][2]string{}
	for _, k := range []string{"year", "month", "day", "date", "name", "folder", "type", "word"} {
		out = append(out, [2]string{k, builtin[k]})
	}
	return out
}

var token = regexp.MustCompile(`\{([^{}]*)\}`)

func tidy(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

type problem string

func (p problem) Error() string { return string(p) }

func say(f string, a ...any) error { return problem(fmt.Sprintf(f, a...)) }

// place checks a folder or path with braces in it.
func place(s, what string, known []string) error {
	if len(s) > 400 {
		return say("%s is too long.", what)
	}
	for _, m := range token.FindAllStringSubmatch(s, -1) {
		k := m[1]
		if strings.HasPrefix(k, "?") || slices.ContainsFunc(known, func(n string) bool { return strings.EqualFold(n, k) }) {
			continue
		}
		return say("%s has {%s} in it, which this job does not know.", what, k)
	}
	rest := token.ReplaceAllString(s, "x")
	if strings.ContainsAny(rest, "{}") {
		return say("%s has a brace without its partner.", what)
	}
	if err := names.Check(strings.Trim(rest, "/")); err != nil {
		return say("%s cannot be used: %s.", what, err)
	}
	return nil
}

func fields(fs []Field, need bool) error {
	if need && len(fs) == 0 {
		return say("Name at least one value to look for.")
	}
	if len(fs) > 40 {
		return say("There is room for 40 values.")
	}
	seen := map[string]bool{}
	for i := range fs {
		f := &fs[i]
		f.Name, f.After = strings.TrimSpace(f.Name), tidy(f.After)
		k := names.Key(f.Name)
		switch {
		case f.Name == "" || len([]rune(f.Name)) > 60 || strings.ContainsAny(f.Name, "{}?") || plain.Line(f.Name) != f.Name:
			return say("Value %d needs a short name without braces and question marks.", i+1)
		case seen[k] || builtin[k] != "" && !need:
			return say("The name “%s” is used twice or already has a meaning.", f.Name)
		case len(f.After) == 0:
			return say("Write which words stand in front of “%s”.", f.Name)
		case len(f.After) > 20:
			return say("“%s” has more than 20 words in front of it.", f.Name)
		case !slices.Contains([]string{doc.Word, doc.Words, doc.Amount, doc.Date}, f.Kind):
			return say("“%s” must be a word, a text, an amount or a date.", f.Name)
		}
		for _, w := range f.After {
			if len(w) > 100 || !strings.ContainsFunc(w, func(r rune) bool { return r > ' ' }) {
				return say("The words in front of “%s” are too long.", f.Name)
			}
		}
		seen[k] = true
	}
	return nil
}

// Check tidies a job and reports the first thing that is wrong with it.
func (j *Job) Check() error {
	j.Title, j.About = strings.TrimSpace(j.Title), strings.TrimSpace(j.About)
	switch {
	case !slices.Contains(Kinds, j.Kind):
		return say("This kind of job does not exist.")
	case j.Title == "" || len([]rune(j.Title)) > 80 || plain.Line(j.Title) != j.Title:
		return say("Give the job a name of at most 80 signs.")
	case len([]rune(j.About)) > 600:
		return say("The description has room for 600 signs.")
	case len(j.Questions) > 10:
		return say("There is room for ten questions.")
	}
	j.Only, j.Not = tidy(j.Only), tidy(j.Not)
	for _, p := range append(slices.Clone(j.Only), j.Not...) {
		if err := names.Pattern(asked.ReplaceAllString(p, "x")); err != nil {
			return say("“%s”: %s.", plain.Cut(p, 60), err)
		}
	}
	keys := []string{}
	for i := range j.Questions {
		q := &j.Questions[i]
		q.Key, q.Text = strings.TrimSpace(q.Key), strings.TrimSpace(q.Text)
		if q.Kind == "" {
			q.Kind = "text"
		}
		if q.Key == "" || len(q.Key) > 40 || strings.ContainsAny(q.Key, "{}?") || slices.Contains(keys, q.Key) {
			return say("Question %d needs a short name of its own.", i+1)
		}
		if q.Text == "" || len([]rune(q.Text)) > 200 {
			return say("Write the question for “%s”.", q.Key)
		}
		if !slices.Contains([]string{"text", "date", "place"}, q.Kind) {
			return say("The answer to “%s” is a text, a date or a place.", q.Key)
		}
		keys = append(keys, q.Key)
	}
	n := 0
	for k, on := range map[string]bool{"sort": j.Sort != nil, "doubles": j.Doubles != nil, "collect": j.Collect != nil, "fill": j.Fill != nil, "compare": j.Compare != nil, "overview": j.Overview != nil} {
		if on {
			if n++; k != j.Kind {
				return say("The parts of this job do not belong together.")
			}
		}
	}
	if n != 1 {
		return say("This job is not complete.")
	}
	if err := j.part(); err != nil {
		return err
	}
	b, _ := json.Marshal(j)
	for _, m := range asked.FindAllStringSubmatch(string(b), -1) {
		if !slices.Contains(keys, strings.TrimSpace(m[1])) {
			return say("{?%s} stands in the job, but there is no such question.", m[1])
		}
	}
	return nil
}

var asked = regexp.MustCompile(`\{\?([^{}]*)\}`)

func (j *Job) part() error {
	known := []string{}
	for k := range builtin {
		known = append(known, k)
	}
	switch j.Kind {
	case "sort":
		s := j.Sort
		if err := fields(s.Fields, false); err != nil {
			return err
		}
		for _, f := range s.Fields {
			known = append(known, f.Name)
		}
		if len(s.Rules) == 0 && s.Rest == "" {
			return say("Write at least one rule.")
		}
		if len(s.Rules) > 100 {
			return say("There is room for 100 rules.")
		}
		for i := range s.Rules {
			r, w := &s.Rules[i], fmt.Sprintf("Rule %d", i+1)
			r.Name, r.Words = tidy(r.Name), tidy(r.Words)
			r.To, r.As = strings.Trim(strings.TrimSpace(r.To), "/"), strings.TrimSpace(r.As)
			for _, p := range r.Name {
				if err := names.Pattern(asked.ReplaceAllString(p, "x")); err != nil {
					return say("%s, “%s”: %s.", w, plain.Cut(p, 60), err)
				}
			}
			if len(r.Name)+len(r.Words) == 0 && r.Type == "" && r.Older == 0 {
				return say("%s has no condition. Use the folder for the rest instead.", w)
			}
			if r.Type != "" && Types[r.Type] == nil || r.Older < 0 || r.Older > 36500 {
				return say("%s has a condition that does not exist.", w)
			}
			if r.To == "" && r.As == "" {
				return say("%s does not say where the files go or what they are called.", w)
			}
			if r.To != "" {
				if err := place(r.To, "The folder of rule "+fmt.Sprint(i+1), known); err != nil {
					return err
				}
			}
			if r.As != "" {
				if strings.Contains(r.As, "/") {
					return say("The name of rule %d must not have a / in it. Folders belong in the field before it.", i+1)
				}
				if err := place(r.As, "The name of rule "+fmt.Sprint(i+1), known); err != nil {
					return err
				}
			}
			if len(r.Words) == 0 && (strings.Contains(r.To, "{word}") || strings.Contains(r.As, "{word}")) {
				return say("%s uses {word} without looking for words.", w)
			}
		}
		if s.Rest = strings.Trim(strings.TrimSpace(s.Rest), "/"); s.Rest != "" {
			return place(s.Rest, "The folder for the rest", []string{"year", "month", "day", "date", "folder", "type", "name"})
		}
	case "doubles":
		d := j.Doubles
		if !slices.Contains([]string{"newest", "oldest", "shortest"}, d.Keep) {
			return say("Choose which of the equal files stays.")
		}
		if d.To = strings.Trim(strings.TrimSpace(d.To), "/"); d.To == "" {
			d.To = "Set aside"
		}
		return place(d.To, "The folder for the doubles", nil)
	case "collect":
		c := j.Collect
		if c.Rows {
			c.Fields, c.Columns = nil, tidy(c.Columns)
		} else {
			c.Columns = nil
			if err := fields(c.Fields, true); err != nil {
				return err
			}
		}
		return table(&c.Out, "The name of the table")
	case "fill":
		f := j.Fill
		f.Template, f.Table, f.Out = strings.TrimSpace(f.Template), strings.TrimSpace(f.Table), strings.TrimSpace(f.Out)
		if e := strings.ToLower(path.Ext(f.Template)); e != ".docx" && e != ".txt" && e != ".md" && !strings.Contains(f.Template, "{?") {
			return say("The letter must be a .docx, .txt or .md file.")
		}
		if e := strings.ToLower(path.Ext(f.Table)); e != ".xlsx" && e != ".csv" && !strings.Contains(f.Table, "{?") {
			return say("The table must be a .xlsx or .csv file.")
		}
		if f.Together && strings.HasSuffix(strings.ToLower(f.Template), ".docx") {
			return say("Only plain texts can be put together in one file.")
		}
		for what, p := range map[string]string{"The place of the letter": f.Template, "The place of the table": f.Table, "The name of the new files": f.Out} {
			// the names of the columns are only known when the table is read
			if err := place(p, what, columns(p)); err != nil {
				return err
			}
		}
		if !f.Together && !strings.Contains(f.Out, "{") {
			return say("Put the name of a column in braces into the name of the new files, so that each gets a name of its own.")
		}
	case "compare":
		c := j.Compare
		c.Left, c.Right = strings.Trim(strings.TrimSpace(c.Left), "/"), strings.Trim(strings.TrimSpace(c.Right), "/")
		if err := place(c.Left, "The first place", nil); err != nil {
			return err
		}
		if err := place(c.Right, "The second place", nil); err != nil {
			return err
		}
		if names.Key(c.Left) == names.Key(c.Right) {
			return say("Choose two different places.")
		}
		if c.Out = strings.TrimSpace(c.Out); c.Out != "" {
			return table(&c.Out, "The name of the report")
		}
	case "overview":
		if j.Overview.Out = strings.TrimSpace(j.Overview.Out); j.Overview.Out != "" {
			return table(&j.Overview.Out, "The name of the report")
		}
	}
	return nil
}

func columns(s string) (out []string) {
	for _, m := range token.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

func table(p *string, what string) error {
	*p = strings.Trim(strings.TrimSpace(*p), "/")
	if e := strings.ToLower(path.Ext(*p)); e != ".xlsx" && e != ".csv" {
		return say("%s must end with .xlsx or .csv.", what)
	}
	return place(*p, what, []string{"year", "month", "day", "date"})
}

// With puts the answers in. The answer to a question is never read as a pattern, a brace or a way out of the folder.
func (j Job) With(answers map[string]string) (Job, error) {
	b, err := json.Marshal(j)
	if err != nil {
		return j, err
	}
	var c Job
	if err := json.Unmarshal(b, &c); err != nil {
		return j, err
	}
	for _, q := range c.Questions {
		a := strings.TrimSpace(answers[q.Key])
		switch {
		case a == "":
			return j, say("%s This has no answer yet.", q.Text)
		case len([]rune(a)) > 300 || plain.Line(a) != a:
			return j, say("The answer to “%s” is too long or has signs that cannot be seen.", q.Text)
		case strings.ContainsAny(a, "{}*"):
			return j, say("The answer to “%s” must not have braces or stars in it.", q.Text)
		}
		if q.Kind == "date" {
			d, ok := value.ParseDate(a, value.Style{})
			if !ok || d.Doubt != "" {
				return j, say("The answer to “%s” must be a date such as 2026-12-31.", q.Text)
			}
			a = d.ISO()
		}
		if q.Kind == "place" {
			a = strings.Trim(a, "/")
			if err := names.Check(a); err != nil {
				return j, say("The answer to “%s” cannot be used: %s.", q.Text, err)
			}
		}
		part := a
		if q.Kind != "place" {
			if part = names.Clean(a); part == "" {
				return j, say("The answer to “%s” has no letters or digits.", q.Text)
			}
		}
		key := "{?" + q.Key + "}"
		in := func(v string, ps ...*string) {
			for _, p := range ps {
				*p = strings.ReplaceAll(*p, key, v)
			}
		}
		list := func(xs []string) {
			for i := range xs {
				in(a, &xs[i])
			}
		}
		list(c.Only)
		list(c.Not)
		switch {
		case c.Sort != nil:
			in(part, &c.Sort.Rest)
			for i := range c.Sort.Rules {
				r := &c.Sort.Rules[i]
				in(part, &r.To, &r.As)
				list(r.Name)
				list(r.Words)
			}
		case c.Doubles != nil:
			in(part, &c.Doubles.To)
		case c.Collect != nil:
			in(part, &c.Collect.Out)
		case c.Fill != nil:
			in(part, &c.Fill.Template, &c.Fill.Table, &c.Fill.Out)
		case c.Compare != nil:
			in(part, &c.Compare.Left, &c.Compare.Right, &c.Compare.Out)
		case c.Overview != nil:
			in(part, &c.Overview.Out)
		}
	}
	c.Questions = nil
	if err := c.Check(); err != nil {
		return j, err
	}
	return c, nil
}

func or(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = "“" + x + "”"
	}
	if len(q) < 2 {
		return strings.Join(q, "")
	}
	return strings.Join(q[:len(q)-1], ", ") + " or " + q[len(q)-1]
}

func (f Field) say() string {
	return fmt.Sprintf("Look for %s: the %s after %s.", f.Name, map[string]string{doc.Word: "word", doc.Words: "text", doc.Amount: "amount", doc.Date: "date"}[f.Kind], or(f.After))
}

// Say describes a job in sentences. People approve a recipe by reading them.
func (j Job) Say() []string {
	out := []string{}
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	if len(j.Only) > 0 {
		add("Only files that fit %s.", or(j.Only))
	}
	if len(j.Not) > 0 {
		add("Not files that fit %s.", or(j.Not))
	}
	for _, q := range j.Questions {
		add("Ask: %s (used as {?%s})", q.Text, q.Key)
	}
	switch {
	case j.Sort != nil:
		for _, f := range j.Sort.Fields {
			out = append(out, f.say())
		}
		for _, r := range j.Sort.Rules {
			c := []string{}
			if len(r.Name) > 0 {
				c = append(c, "its name fits "+or(r.Name))
			}
			if len(r.Words) > 0 {
				c = append(c, or(r.Words)+" stands in its name or contents")
			}
			if r.Type != "" {
				c = append(c, "it belongs to the "+r.Type)
			}
			if r.Older > 0 {
				c = append(c, fmt.Sprintf("it was not changed for %d days", r.Older))
			}
			t := []string{}
			if r.To != "" {
				t = append(t, "move it to “"+r.To+"”")
			}
			if r.As != "" {
				t = append(t, "call it “"+r.As+"”")
			}
			add("If %s: %s.", strings.Join(c, " and "), strings.Join(t, " and "))
		}
		if j.Sort.Rest != "" {
			add("Move everything else to “%s”.", j.Sort.Rest)
		} else {
			add("Leave everything else where it is.")
		}
		if j.Sort.Tidy {
			add("Remove folders that become empty.")
		}
	case j.Doubles != nil:
		add("Find files with the same contents. Keep the one with the %s, move the others to “%s”.", map[string]string{"newest": "newest date", "oldest": "oldest date", "shortest": "shortest name"}[j.Doubles.Keep], j.Doubles.To)
		if j.Doubles.Versions {
			add("Find names that look like older versions of a file, and ask about each one.")
		}
	case j.Collect != nil:
		c := j.Collect
		if c.Rows {
			if len(c.Columns) > 0 {
				add("Take the columns %s of every table.", or(c.Columns))
			} else {
				add("Take all rows of every table and put equal columns together.")
			}
		}
		for _, f := range c.Fields {
			out = append(out, f.say())
		}
		if c.Sum {
			add("Add up the columns with amounts.")
		}
		if c.Replace {
			add("Write “%s”. Replace the one of last time and keep a copy of it.", c.Out)
		} else {
			add("Write “%s”. If the name is taken, write a new one beside it.", c.Out)
		}
	case j.Fill != nil:
		if j.Fill.Together {
			add("Fill in “%s” for every row of “%s” and write all of them into “%s”.", j.Fill.Template, j.Fill.Table, j.Fill.Out)
		} else {
			add("Fill in “%s” for every row of “%s” and write one file each, called “%s”.", j.Fill.Template, j.Fill.Table, j.Fill.Out)
		}
	case j.Compare != nil:
		add("Compare “%s” with “%s”.", j.Compare.Left, j.Compare.Right)
		if j.Compare.Out != "" {
			add("Write the differences into “%s”.", j.Compare.Out)
		}
	case j.Overview != nil:
		add("Count files by type and year, and list the largest and oldest ones.")
		if j.Overview.Out != "" {
			add("Write the result into “%s”.", j.Overview.Out)
		}
	}
	return out
}

// Read reads a job from JSON and refuses parts it does not know.
func Read(b []byte) (Job, error) {
	var j Job
	if len(b) > 200<<10 {
		return j, errors.New("The recipe is too large.")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(&j); err != nil {
		if s := err.Error(); strings.Contains(s, "unknown field") {
			return j, say("The recipe has a part this version does not know: %s.", strings.TrimPrefix(s, "json: unknown field "))
		}
		return j, say("The recipe cannot be read. It must be one JSON object.")
	}
	if d.More() {
		return j, say("The recipe cannot be read. Something stands after its end.")
	}
	return j, j.Check()
}
