package job

import (
	"context"
	"errors"
	"fmt"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

// What a change does.
const (
	Move    = "move"
	Make    = "make"
	Replace = "replace"
)

// Change is one thing that will happen, if a person lets it.
type Change struct {
	N     int    `json:"n"`
	Do    string `json:"do"`
	From  string `json:"from,omitempty"`
	To    string `json:"to"`
	Why   string `json:"why,omitempty"`
	Doubt string `json:"doubt,omitempty"` // why a person has to decide
	On    bool   `json:"on"`
	By    string `json:"by,omitempty"` // “model” or “you”
	Size  int64  `json:"size,omitempty"`
	Time  int64  `json:"time,omitempty"`
	Sum   string `json:"sum,omitempty"`  // the contents it must still have
	Twin  string `json:"twin,omitempty"` // the equal file that stays
	Body  string `json:"body,omitempty"` // where the new contents are kept
	Was   string `json:"was,omitempty"`  // the place the plan had proposed
}

// Cell is a value in the table of a plan.
type Cell struct {
	Text    string `json:"text"`
	Unit    string `json:"unit,omitempty"`
	Kind    string `json:"kind,omitempty"`
	At      string `json:"at,omitempty"`
	Doubt   string `json:"doubt,omitempty"`
	Options []Cell `json:"options,omitempty"`
	By      string `json:"by,omitempty"`
}

// Line is a row of the table.
type Line struct {
	File  string `json:"file"`
	Cells []Cell `json:"cells"`
}

// Table is what a job collects.
type Table struct {
	Columns []string `json:"columns"`
	Kinds   []string `json:"kinds"`
	Lines   []Line   `json:"lines"`
	Sum     bool     `json:"sum,omitempty"`
	First   string   `json:"first,omitempty"` // heading of the column with the files
	Plain   bool     `json:"plain,omitempty"` // a report without places
}

// Diff is one difference between two folders or files.
type Diff struct {
	What  string `json:"what"` // left, right, changed, moved
	Left  string `json:"left,omitempty"`
	Right string `json:"right,omitempty"`
	Say   string `json:"say,omitempty"`
}

// Plan is the result.
type Plan struct {
	Job     Job         `json:"job"`
	Changes []Change    `json:"changes"`
	Table   *Table      `json:"table,omitempty"`
	Diffs   []Diff      `json:"diffs,omitempty"`
	Texts   [2]string   `json:"texts,omitzero"` // of two files that are compared
	Look    *Look       `json:"look,omitempty"`
	Left    []tree.Left `json:"left,omitempty"`
	Notes   []string    `json:"notes,omitempty"`
	Seen    int         `json:"seen"` // files looked at
	Right   int         `json:"right,omitempty"`
}

// Maker works out plans.
type Maker struct {
	Tree     *tree.Tree
	Style    value.Style
	Now      time.Time
	Keep     func(name string, b []byte) (string, error) // keeps the contents of a new file until it is written
	Progress func(what string, done, all int)

	list *tree.List
	mu   sync.Mutex
	docs map[string]*read
}

type read struct {
	doc *doc.Doc
	err error
}

func (m *Maker) progress(what string, done, all int) {
	if m.Progress != nil {
		m.Progress(what, done, all)
	}
}

// open reads a document once.
func (m *Maker) open(p string) (*doc.Doc, error) {
	m.mu.Lock()
	r := m.docs[p]
	m.mu.Unlock()
	if r != nil {
		return r.doc, r.err
	}
	r = &read{}
	if !doc.Readable(p) {
		r.err = doc.ErrKind
	} else if b, err := m.Tree.Bytes(p, doc.Largest); err != nil {
		r.err = errors.New(tree.Reason(err))
	} else {
		r.doc, r.err = doc.Read(p, b)
	}
	m.mu.Lock()
	if len(m.docs) > 200 { // the contents of a large folder do not have to fit in memory
		clear(m.docs)
	}
	m.docs[p] = r
	m.mu.Unlock()
	return r.doc, r.err
}

// each runs fn for all files, several at once.
func each[T any](ctx context.Context, xs []T, fn func(int, T), done func(int)) error {
	n := min(max(1, runtime.NumCPU()-1), 6)
	next, mu, wg, count := 0, sync.Mutex{}, sync.WaitGroup{}, 0
	for range n {
		wg.Go(func() {
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(xs) || ctx.Err() != nil {
					return
				}
				fn(i, xs[i])
				mu.Lock()
				count++
				if count%50 == 0 {
					done(count)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

// Plan looks at the folder and proposes changes.
func (m *Maker) Plan(ctx context.Context, j Job) (*Plan, error) {
	if len(j.Questions) > 0 {
		return nil, errors.New("the questions of this recipe have no answers yet")
	}
	if err := j.Check(); err != nil {
		return nil, err
	}
	m.docs = map[string]*read{}
	var err error
	if m.list, err = m.Tree.Scan(ctx, func(n int) { m.progress("Looking at the folder", n, 0) }); err != nil {
		return nil, err
	}
	p := &Plan{Job: j, Left: m.list.Left}
	fs := []tree.File{}
	for _, f := range m.list.Files {
		if len(j.Only) > 0 && !slices.ContainsFunc(j.Only, func(x string) bool { return names.Match(x, f.Path) }) || slices.ContainsFunc(j.Not, func(x string) bool { return names.Match(x, f.Path) }) {
			continue
		}
		fs = append(fs, f)
	}
	p.Seen = len(fs)
	switch j.Kind {
	case "sort":
		err = m.sort(ctx, p, fs)
	case "doubles":
		err = m.doubles(ctx, p, fs)
	case "collect":
		err = m.collect(ctx, p, fs)
	case "fill":
		err = m.fill(ctx, p)
	case "compare":
		err = m.compare(ctx, p, fs)
	case "overview":
		err = m.overview(p, fs)
	}
	if err != nil {
		return nil, err
	}
	m.settle(p)
	for i := range p.Changes {
		p.Changes[i].N = i + 1
		p.Changes[i].Was = p.Changes[i].To
	}
	return p, nil
}

// Settle gives every change that is to happen a place of its own. Names count as
// equal when only the case differs, so the result is the same on every computer.
// It is called again right before a run, when a person may have crossed out changes.
func Settle(cs []*Change, t *tree.Tree, l *tree.List) {
	leaves := map[string]bool{} // names that become free
	for _, c := range cs {
		if c.Do == Move && c.From != c.To {
			leaves[c.From] = true
		}
	}
	files, dirs := map[string]bool{}, map[string]string{} // new ones
	for _, c := range cs {
		if c.Do == Replace {
			files[names.Key(c.To)] = true
		}
	}
	free := func(to, own string) bool {
		k := names.Key(to)
		if files[k] || dirs[k] != "" {
			return false
		}
		s, ok := l.Taken(to)
		return !ok || leaves[s] || s == own
	}
	for _, c := range cs {
		if c.Do == Replace {
			continue
		}
		parts, stop := strings.Split(c.To, "/"), ""
		for i := 1; i < len(parts); i++ {
			d := strings.Join(parts[:i], "/")
			if s, ok := l.Taken(d); ok {
				copy(parts, strings.Split(s, "/"))
				if !l.IsDir(s) {
					stop = s
				}
			} else if s := dirs[names.Key(d)]; s != "" {
				copy(parts, strings.Split(s, "/"))
			} else if files[names.Key(d)] {
				stop = d
			}
			if stop != "" {
				break
			}
		}
		if stop != "" {
			c.On, c.Doubt = false, "“"+tree.Show(stop)+"” is not a folder that can be used"
			continue
		}
		want := strings.Join(parts, "/")
		to := want
		for n := 2; !free(to, c.From) && n < 1000000; n++ {
			to = names.Numbered(want, n)
		}
		if to != want && !strings.Contains(c.Why, "was taken") {
			c.Why = strings.TrimPrefix(c.Why+"; the name “"+tree.Show(path.Base(want))+"” was taken", "; ")
		}
		if never, fixed, _ := t.Says(to); never || fixed {
			c.On, c.Doubt = false, "a folder rule keeps “"+tree.Show(to)+"” as it is"
			continue
		}
		c.To = to
		files[names.Key(to)] = true
		for i := range to {
			if to[i] == '/' {
				if k := names.Key(to[:i]); dirs[k] == "" {
					dirs[k] = to[:i]
				}
			}
		}
	}
}

func (m *Maker) settle(p *Plan) {
	var sure, ask []*Change
	for i := range p.Changes {
		c := &p.Changes[i]
		if c.On = c.Doubt == ""; c.On {
			sure = append(sure, c)
		} else {
			ask = append(ask, c)
		}
	}
	Settle(sure, m.Tree, m.list)
	Settle(append(slices.Clone(sure), ask...), m.Tree, m.list)
	p.Changes = slices.DeleteFunc(p.Changes, func(c Change) bool {
		if c.Do == Move && c.From == c.To {
			p.Right++
			return true
		}
		return false
	})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
