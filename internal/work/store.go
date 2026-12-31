package work

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

// Store keeps plans and runs in the program's own folder.
type Store struct{ Dir string }

var idRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

func newID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().UTC().Format("20060102-150405-") + hex.EncodeToString(b)
}

// Head describes a saved plan.
type Head struct {
	ID     string    `json:"id"`
	Folder string    `json:"folder"`
	Title  string    `json:"title"`
	Kind   string    `json:"kind"`
	Made   time.Time `json:"made"`
	By     string    `json:"by,omitempty"`
	Run    string    `json:"run,omitempty"`
	On     int       `json:"on"`
	Ask    int       `json:"ask"`
	All    int       `json:"all"`
}

// Saved is a plan with the decisions of the person.
type Saved struct {
	Head
	Plan  *job.Plan
	dir   string
	marks *os.File
}

func (s *Store) at(kind, id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", fs.ErrNotExist
	}
	return filepath.Join(s.Dir, kind, id), nil
}

// Draft is a place for the new files of a plan that is being made.
type Draft struct {
	id, dir string
	n       int
}

// Draft begins a plan.
func (s *Store) Draft() (*Draft, error) {
	id := newID()
	d := filepath.Join(s.Dir, "plans", id)
	return &Draft{id: id, dir: d}, os.MkdirAll(filepath.Join(d, "new"), 0o700)
}

// Keep stores the contents of a new file.
func (d *Draft) Keep(_ string, b []byte) (string, error) {
	d.n++
	n := fmt.Sprint(d.n)
	return n, os.WriteFile(filepath.Join(d.dir, "new", n), b, 0o600)
}

// Drop removes a plan that was not finished.
func (d *Draft) Drop() { _ = os.RemoveAll(d.dir) }

// Save keeps a finished plan.
func (s *Store) Save(d *Draft, folder, by string, p *job.Plan) (*Saved, error) {
	v := &Saved{Head: Head{ID: d.id, Folder: folder, Title: p.Job.Title, Kind: p.Job.Kind, Made: time.Now(), By: by}, Plan: p, dir: d.dir}
	v.count()
	if err := save(filepath.Join(d.dir, "plan.json"), p); err != nil {
		return nil, err
	}
	return v, save(filepath.Join(d.dir, "head.json"), v.Head)
}

func (v *Saved) count() {
	v.On, v.Ask, v.All = 0, 0, len(v.Plan.Changes)
	for _, c := range v.Plan.Changes {
		if c.On {
			v.On++
		} else if c.Doubt != "" {
			v.Ask++
		}
	}
}

// Plan loads a plan with all decisions.
func (s *Store) Plan(id string) (*Saved, error) {
	d, err := s.at("plans", id)
	if err != nil {
		return nil, err
	}
	v := &Saved{Plan: &job.Plan{}, dir: d}
	if err := load(filepath.Join(d, "head.json"), &v.Head); err != nil {
		return nil, err
	}
	if err := load(filepath.Join(d, "plan.json"), v.Plan); err != nil {
		return nil, err
	}
	if f, err := os.Open(filepath.Join(d, "marks.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var m Mark
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				_ = v.apply(m)
			}
		}
		_ = f.Close()
	}
	v.count()
	return v, nil
}

// Plans lists the plans, the newest first.
func (s *Store) Plans() []Head {
	out := []Head{}
	es, _ := os.ReadDir(filepath.Join(s.Dir, "plans"))
	for _, e := range es {
		var h Head
		if load(filepath.Join(s.Dir, "plans", e.Name(), "head.json"), &h) == nil && h.ID == e.Name() {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b Head) int { return b.Made.Compare(a.Made) })
	return out
}

// Discard removes a plan.
func (s *Store) Discard(id string) error {
	d, err := s.at("plans", id)
	if err != nil {
		return err
	}
	return os.RemoveAll(d)
}

// Body is the file with new contents of a change.
func (v *Saved) Body(id string) (string, error) {
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return "", fs.ErrNotExist
	}
	return filepath.Join(v.dir, "new", id), nil
}

// Mark is a decision about a plan.
type Mark struct {
	N    int         `json:"n,omitempty"`   // change
	On   *bool       `json:"on,omitempty"`  // happens or not
	To   *string     `json:"to,omitempty"`  // another place
	All  string      `json:"all,omitempty"` // “sure” or “ask”: all changes of this group
	By   string      `json:"by,omitempty"`
	Why  string      `json:"why,omitempty"`
	Row  int         `json:"row,omitempty"` // of the table, from 1
	Col  int         `json:"col,omitempty"`
	Pick int         `json:"pick,omitempty"` // one of the values that were found
	Text *string     `json:"text,omitempty"`
	At   string      `json:"at,omitempty"`
	New  *job.Change `json:"new,omitempty"`
}

func (v *Saved) apply(m Mark) error {
	p := v.Plan
	switch {
	case m.New != nil:
		p.Changes = append(p.Changes, *m.New)
		p.Left = slices.DeleteFunc(p.Left, func(l tree.Left) bool { return l.Path == m.New.From })
	case m.All != "" && m.On != nil:
		for i := range p.Changes {
			c := &p.Changes[i]
			if (c.Doubt != "") == (m.All == "ask") && (c.By != "model" || !*m.On) {
				c.On = *m.On
			}
		}
	case m.N > 0 && m.N <= len(p.Changes):
		c := &p.Changes[m.N-1]
		if m.To != nil {
			if c.Do == job.Replace {
				return errors.New("a file that is replaced keeps its place")
			}
			to := strings.TrimRight(strings.TrimSpace(*m.To), "/")
			if err := names.Check(to); err != nil {
				return err
			}
			if to == c.From {
				return errors.New("this is where the file is already; cross the change out instead")
			}
			c.To, c.By, c.On = to, m.By, m.By != "model"
			if m.By == "model" {
				c.Doubt, c.Why = "proposed by a language model; have a look", plain.Cut(plain.Line(m.Why), 300)
			} else {
				c.Doubt = ""
			}
		}
		if m.On != nil {
			c.On = *m.On
		}
	case m.Row > 0 && p.Table != nil && m.Row <= len(p.Table.Lines) && m.Col > 0 && m.Col <= len(p.Table.Columns):
		c := &p.Table.Lines[m.Row-1].Cells[m.Col-1]
		switch {
		case m.Pick > 0 && m.Pick <= len(c.Options):
			o, all := c.Options[m.Pick-1], c.Options
			*c = o
			c.Options, c.By, c.Doubt = all, "you", ""
		case m.Text != nil:
			t, unit := strings.TrimSpace(*m.Text), c.Unit
			if t != "" {
				switch p.Table.Kinds[m.Col-1] {
				case "amount":
					a, ok := value.ParseAmount(t, value.Style{Decimal: "."})
					if !ok {
						return errors.New("“" + plain.Cut(t, 40) + "” is not a number; write it like 1234.50")
					}
					if t = a.String(); a.Unit != "" {
						unit = a.Unit
					}
				case "date":
					d, ok := value.ParseDate(t, value.Style{})
					if !ok || d.Doubt != "" {
						return errors.New("“" + plain.Cut(t, 40) + "” is not a clear date; write it like 2026-12-31")
					}
					t = d.ISO()
				}
			}
			c.Text, c.Unit, c.By, c.Doubt, c.At = plain.Cut(t, 2000), unit, m.By, "", m.At
			if m.By == "model" {
				c.Doubt = "proposed by a language model; have a look"
			} else if m.At == "" {
				c.At = "written by you"
			}
		case m.On != nil && *m.On:
			c.Doubt, c.By = "", "you"
		}
	default:
		return errors.New("this change does not exist")
	}
	return nil
}

// Decide applies a decision and keeps it.
func (v *Saved) Decide(m Mark) error {
	if v.Run != "" {
		return errors.New("this plan was already carried out")
	}
	if err := v.apply(m); err != nil {
		return err
	}
	if v.marks == nil {
		f, err := os.OpenFile(filepath.Join(v.dir, "marks.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		v.marks = f
	}
	b, _ := json.Marshal(m)
	if _, err := v.marks.Write(append(b, '\n')); err != nil {
		return err
	}
	v.count()
	return save(filepath.Join(v.dir, "head.json"), v.Head)
}

// Close frees the plan.
func (v *Saved) Close() {
	if v.marks != nil {
		_ = v.marks.Close()
		v.marks = nil
	}
}

// Final works out what would really happen now: names may be free or taken because of what was crossed out.
func (v *Saved) Final(ctx context.Context, t *tree.Tree) ([]job.Change, *tree.List, error) {
	l, err := t.Scan(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	out := []job.Change{}
	for _, c := range v.Plan.Changes {
		if c.On {
			c.Doubt = ""
			if c.Was != "" && c.By == "" { // a number behind the name is only needed while the name is taken
				c.To = c.Was
			}
			out = append(out, c)
		}
	}
	ps := make([]*job.Change, len(out))
	for i := range out {
		ps[i] = &out[i]
	}
	job.Settle(ps, t, l)
	return out, l, nil
}

// Start writes down the steps of a plan. Nothing in the folder is changed yet.
func (s *Store) Start(ctx context.Context, v *Saved, rules []tree.Rule, by string) (*Work, error) {
	if v.Run != "" {
		return nil, errors.New("this plan was already carried out; make a new one")
	}
	release, ok := hold(v.Folder)
	if !ok {
		return nil, ErrBusy
	}
	t, err := tree.Open(v.Folder, rules)
	if err != nil {
		release()
		return nil, err
	}
	w := &Work{Run: Run{ID: newID(), Folder: v.Folder, Title: v.Title, Kind: v.Kind, By: by, Began: time.Now(), State: Going}, tree: t, release: release}
	ok = false
	defer func() {
		if !ok {
			w.Close()
			_ = os.RemoveAll(w.dir)
		}
	}()
	w.dir = filepath.Join(s.Dir, "runs", w.ID)
	cs, l, err := v.Final(ctx, t)
	if err != nil {
		return nil, err
	}
	go1 := cs[:0]
	blocked := []job.Change{}
	for _, c := range cs {
		if c.On {
			go1 = append(go1, c)
		} else {
			blocked = append(blocked, c)
		}
	}
	if len(go1) == 0 {
		if len(blocked) > 0 {
			return nil, errors.New("none of the changes can happen: " + blocked[0].Doubt)
		}
		return nil, errors.New("there is nothing to do: every change is crossed out")
	}
	if err := contents(w.dir, go1, v.Plan.Table, v.Body); err != nil {
		return nil, err
	}
	w.Steps = Steps(w.ID, go1, v.Plan.Job.Sort != nil && v.Plan.Job.Sort.Tidy, t, l)
	for i := range w.Steps {
		if x := &w.Steps[i]; x.Do == create || x.Do == replace {
			for _, c := range go1 {
				if c.N == x.Change {
					x.Sum = c.Sum
				}
			}
		}
	}
	for _, x := range w.Steps {
		if x.Do == replace {
			w.Kept++
		}
	}
	w.Run.Steps = len(w.Steps)
	if err := save(filepath.Join(w.dir, "steps.json"), w.Steps); err != nil {
		return nil, err
	}
	if err := w.note(); err != nil {
		return nil, err
	}
	if err := w.read(); err != nil {
		return nil, err
	}
	v.Run = w.ID
	if err := save(filepath.Join(v.dir, "head.json"), v.Head); err != nil {
		return nil, err
	}
	ok = true
	return w, nil
}

// Open opens a run again, to go on or to take it back.
func (s *Store) Open(id string, rules []tree.Rule) (*Work, error) {
	w, err := s.Look(id)
	if err != nil {
		return nil, err
	}
	release, ok := hold(w.Folder)
	if !ok {
		return nil, ErrBusy
	}
	w.release = release
	if w.tree, err = tree.Open(w.Folder, rules); err != nil {
		w.Close()
		return nil, err
	}
	if err := w.read(); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// Look reads a run without touching its folder.
func (s *Store) Look(id string) (*Work, error) {
	d, err := s.at("runs", id)
	if err != nil {
		return nil, err
	}
	w := &Work{dir: d}
	if err := load(filepath.Join(d, "run.json"), &w.Run); err != nil {
		return nil, err
	}
	if w.Gone {
		return w, nil
	}
	if err := load(filepath.Join(d, "steps.json"), &w.Steps); err != nil {
		return nil, err
	}
	w.Results, w.lost = make([]Result, len(w.Steps)), map[string]string{}
	if f, err := os.Open(filepath.Join(d, "journal.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var e entry
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				break
			}
			w.learn(e)
		}
		_ = f.Close()
	}
	return w, nil
}

// Runs lists the runs, the newest first.
func (s *Store) Runs() []Run {
	out := []Run{}
	es, _ := os.ReadDir(filepath.Join(s.Dir, "runs"))
	for _, e := range es {
		var r Run
		if load(filepath.Join(s.Dir, "runs", e.Name(), "run.json"), &r) == nil && r.ID == e.Name() {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Run) int { return b.Began.Compare(a.Began) })
	return out
}

// Old returns the kept copy of a replaced file.
func (w *Work) Old(i int) (string, string, bool) {
	if w.Gone || i < 0 || i >= len(w.Steps) || w.Steps[i].Do != replace {
		return "", "", false
	}
	_, err := os.Stat(w.kept(i))
	return w.kept(i), w.Steps[i].To, err == nil
}

// Forget removes the kept copies and the steps of a run. It cannot be taken back afterwards.
func (s *Store) Forget(id string) error {
	w, err := s.Look(id)
	if err != nil {
		return err
	}
	if w.State == Going || w.State == Stopped || w.State == Backing {
		return errors.New("this run has not ended; go on with it or take it back first")
	}
	w.Gone = true
	if err := save(filepath.Join(w.dir, "run.json"), w.Run); err != nil {
		return err
	}
	for _, n := range []string{"kept", "new", "steps.json", "journal.jsonl"} {
		if err := os.RemoveAll(filepath.Join(w.dir, n)); err != nil {
			return err
		}
	}
	return nil
}

// Add puts a change into a plan that a language model has proposed. Somebody has to say yes to it.
func (v *Saved) Add(c job.Change) error {
	c.N, c.On, c.By, c.Was = len(v.Plan.Changes)+1, false, "model", c.To
	c.Doubt, c.Why = "proposed by a language model; have a look", plain.Cut(plain.Line(c.Why), 300)
	if err := names.Check(c.To); err != nil {
		return err
	}
	return v.Decide(Mark{New: &c})
}
