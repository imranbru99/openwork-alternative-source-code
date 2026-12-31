// Package work carries out a plan and takes it back.
//
// The steps are written down before the first one is done. In front of each
// group of steps the journal says which come next, and afterwards what became
// of them. After a crash the folder itself is asked what was done, so nothing
// is done twice and nothing is forgotten. No step ever replaces a file without
// keeping it, and a name that is taken stays taken.
package work

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
)

// Kinds of steps.
const (
	mkdir   = "mkdir"
	rmdir   = "rmdir"
	move    = "move"
	create  = "make"
	replace = "replace"
)

// Step is one action on the folder.
type Step struct {
	Do     string      `json:"do"`
	From   string      `json:"from,omitempty"`
	To     string      `json:"to"`
	Size   int64       `json:"size,omitempty"` // what the file must still be
	Time   int64       `json:"time,omitempty"`
	Sum    string      `json:"sum,omitempty"` // of the contents it must have, or of the new ones
	Twin   string      `json:"twin,omitempty"`
	Body   string      `json:"body,omitempty"` // file with the new contents
	Mode   fs.FileMode `json:"mode,omitempty"`
	Change int         `json:"change,omitempty"`
	Home   string      `json:"home,omitempty"` // for short-lived names: where the file came from
}

// States of a run.
const (
	Going   = "going"
	Done    = "done"
	Stopped = "stopped" // can go on or be taken back
	Backing = "backing" // is being taken back
	Back    = "back"
)

// Run is what is known about a run.
type Run struct {
	ID     string    `json:"id"`
	Folder string    `json:"folder"`
	Title  string    `json:"title"`
	Kind   string    `json:"kind"`
	By     string    `json:"by,omitempty"` // how it was started
	Began  time.Time `json:"began"`
	Ended  time.Time `json:"ended,omitzero"`
	State  string    `json:"state"`
	Why    string    `json:"why,omitempty"` // why it stopped
	Steps  int       `json:"steps"`
	Good   int       `json:"good"`
	Bad    int       `json:"bad"`
	Kept   int       `json:"kept"` // replaced files that are kept
	Gone   bool      `json:"gone,omitempty"`
}

// Result says what became of a step.
type Result struct {
	S   string `json:"s,omitempty"` // done, same (was already so), fail
	Why string `json:"why,omitempty"`
	At  string `json:"at,omitempty"` // where the file is, when it is not where it should be
	U   string `json:"u,omitempty"`  // taken back: done, left
	Not string `json:"not,omitempty"`
}

type entry struct {
	Next []int  `json:"next,omitempty"` // steps that are about to be done
	Undo []int  `json:"undo,omitempty"` // steps that are about to be taken back
	N    int    `json:"n,omitempty"`    // number of the step, from 1
	S    string `json:"s,omitempty"`
	U    string `json:"u,omitempty"`
	Why  string `json:"why,omitempty"`
	At   string `json:"at,omitempty"`
	Turn bool   `json:"turn,omitempty"` // from here on it is taken back
	Lost string `json:"lost,omitempty"` // a short-lived name is about to go to At
}

// Work is an open run.
type Work struct {
	Run
	Results []Result
	Steps   []Step
	Hook    func(point string, step int) error // for tests: called at every point where a computer can fail
	Tell    func(done, all int)

	dir     string
	tree    *tree.Tree
	journal *os.File
	open    []int // announced, without a result
	undoing []int
	lost    map[string]string
	turned  bool
	release func()
}

// ErrBusy says that another run goes on in this folder.
var ErrBusy = errors.New("another run is going on in this folder; wait until it has ended")

var errNoWay = errors.New("this system cannot do it")

func (w *Work) hook(p string, i int) error {
	if w.Hook != nil {
		return w.Hook(p, i)
	}
	return nil
}

func save(p string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return write(p, b)
}

// write replaces a file of the program's own records at once or not at all.
func write(p string, b []byte) error {
	t := p + ".new"
	f, err := os.OpenFile(t, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(t, p)
	}
	if err != nil {
		_ = os.Remove(t)
		return err
	}
	syncDir(filepath.Dir(p))
	return nil
}

func syncDir(d string) {
	if f, err := os.Open(d); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
}

func load(p string, v any) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Steps orders the changes so that every name is free when it is needed.
// Files that swap their names go through a short-lived one.
func Steps(run string, cs []job.Change, tidy bool, t *tree.Tree, l *tree.List) []Step {
	out, dirs := []Step{}, map[string]bool{}
	need := func(p string) {
		for i := range p {
			if p[i] != '/' {
				continue
			}
			d := p[:i]
			if _, ok := l.Taken(d); !ok && !dirs[d] {
				dirs[d] = true
				out = append(out, Step{Do: mkdir, To: d, Mode: 0o755})
			}
		}
	}
	for _, c := range cs {
		need(c.To)
	}
	type node struct {
		c    job.Change
		wait int
	}
	nodes, holds := []*node{}, map[string][]*node{} // which move frees a name
	for _, c := range cs {
		if c.Do == job.Move && c.From != c.To {
			n := &node{c: c}
			nodes = append(nodes, n)
			holds[names.Key(c.From)] = append(holds[names.Key(c.From)], n)
		}
	}
	waits := map[*node][]*node{}
	for _, n := range nodes {
		for _, h := range holds[names.Key(n.c.To)] {
			waits[h] = append(waits[h], n) // a file that only changes its case waits for itself
			n.wait++
		}
	}
	ready := []*node{}
	for _, n := range nodes {
		if n.wait == 0 {
			ready = append(ready, n)
		}
	}
	done, via := map[*node]bool{}, map[*node]string{}
	step := func(n *node, from, to, home string) {
		s := Step{Do: move, From: from, To: to, Size: n.c.Size, Time: n.c.Time, Change: n.c.N, Home: home}
		if from == n.c.From {
			s.Sum, s.Twin = n.c.Sum, n.c.Twin
		}
		out = append(out, s)
	}
	free := func(n *node) {
		for _, x := range waits[n] {
			if x.wait--; x.wait == 0 {
				ready = append(ready, x)
			}
		}
	}
	rest := 0
	for {
		for len(ready) > 0 {
			n := ready[0]
			ready = ready[1:]
			done[n] = true
			if v := via[n]; v != "" {
				step(n, v, n.c.To, n.c.From)
			} else {
				step(n, n.c.From, n.c.To, "")
				free(n)
			}
		}
		for rest < len(nodes) && (done[nodes[rest]] || via[nodes[rest]] != "") {
			rest++
		}
		if rest == len(nodes) {
			break
		}
		n := nodes[rest]
		v := path.Join(path.Dir(n.c.From), fmt.Sprintf("%s%s-%d", names.Mine, run, n.c.N))
		via[n] = v
		step(n, n.c.From, v, n.c.From)
		free(n)
	}
	for _, c := range cs {
		switch c.Do {
		case job.Make:
			out = append(out, Step{Do: create, To: c.To, Body: c.Body, Change: c.N, Mode: 0o644})
		case job.Replace:
			out = append(out, Step{Do: replace, To: c.To, Body: c.Body, Size: c.Size, Time: c.Time, Change: c.N})
		}
	}
	if tidy {
		seen, empty := map[string]bool{}, []string{}
		for _, n := range nodes {
			for d := path.Dir(n.c.From); d != "." && !seen[d]; d = path.Dir(d) {
				seen[d] = true
				empty = append(empty, d)
			}
		}
		slices.SortFunc(empty, func(a, b string) int {
			if x := strings.Count(b, "/") - strings.Count(a, "/"); x != 0 {
				return x
			}
			return strings.Compare(a, b)
		})
		for _, d := range empty {
			if _, fixed, _ := t.Says(d); !fixed {
				out = append(out, Step{Do: rmdir, To: d})
			}
		}
	}
	return out
}

func (w *Work) put(es ...entry) error {
	var b bytes.Buffer
	for _, e := range es {
		x, err := json.Marshal(e)
		if err != nil {
			return err
		}
		b.Write(x)
		b.WriteByte('\n')
	}
	if err := w.hook("journal", 0); err != nil {
		return err
	}
	if _, err := w.journal.Write(b.Bytes()); err != nil {
		return err
	}
	if err := w.journal.Sync(); err != nil {
		return err
	}
	for _, e := range es {
		w.learn(e)
	}
	return nil
}

func (w *Work) learn(e entry) {
	switch {
	case e.Turn:
		w.turned, w.open = true, nil // what was announced before was cleared up
	case e.Lost != "":
		w.lost[e.Lost] = e.At
	case e.Next != nil:
		w.open = e.Next
	case e.Undo != nil:
		w.undoing = e.Undo
	case e.N > 0 && e.N <= len(w.Results):
		r := &w.Results[e.N-1]
		if e.S != "" {
			r.S, r.Why, r.At = e.S, e.Why, e.At
		}
		if e.U != "" {
			r.U, r.Not = e.U, e.Why
			if e.At != "" {
				r.At = e.At
			}
		}
	}
}

func (w *Work) read() error {
	w.Results, w.lost = make([]Result, len(w.Steps)), map[string]string{}
	p := filepath.Join(w.dir, "journal.jsonl")
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	good := 0
	r := bufio.NewReader(bytes.NewReader(b))
	for {
		l, err := r.ReadBytes('\n')
		if err != nil {
			break // a line without its end was being written when the computer stopped
		}
		var e entry
		if json.Unmarshal(l, &e) != nil {
			break
		}
		good += len(l)
		w.learn(e)
	}
	if w.journal, err = os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return err
	}
	if err = w.journal.Truncate(int64(good)); err == nil {
		_, err = w.journal.Seek(0, io.SeekEnd)
	}
	return err
}

// Close ends the work with a run.
func (w *Work) Close() {
	if w.journal != nil {
		_ = w.journal.Close()
	}
	if w.tree != nil {
		_ = w.tree.Close()
	}
	if w.release != nil {
		w.release()
	}
}

func (w *Work) note() error {
	w.Good, w.Bad = 0, 0
	seen := map[int]bool{}
	for i, r := range w.Results {
		s := w.Steps[i]
		if s.Change == 0 {
			continue
		}
		if r.S == "fail" && !seen[s.Change] {
			seen[s.Change] = true
			w.Bad++
		} else if r.S == "done" && (s.Home == "" || s.Home != s.From) {
			w.Good++
		}
	}
	return save(filepath.Join(w.dir, "run.json"), w.Run)
}

const together = 256

// Do goes through all steps that have no result yet.
func (w *Work) Do(ctx context.Context) error {
	if w.turned {
		return errors.New("this run is being taken back")
	}
	w.State, w.Why = Going, ""
	if err := w.note(); err != nil {
		return w.stop(err)
	}
	if err := w.settle(); err != nil {
		return w.stop(err)
	}
	for i := 0; i < len(w.Steps); {
		if err := ctx.Err(); err != nil {
			return w.stop(errors.New("it was stopped by you"))
		}
		batch, results, touched := []int{}, []entry{}, map[string]bool{}
		for ; i < len(w.Steps) && len(batch)+len(results) < together; i++ {
			s := w.Steps[i]
			if w.Results[i].S != "" {
				continue
			}
			// no two steps of a group may use the same name, or a crash could not be cleared up
			keys := []string{names.Key(s.To)}
			if s.From != "" {
				keys = append(keys, names.Key(s.From))
			}
			if (touched[keys[0]] || len(keys) > 1 && touched[keys[1]] || s.Do == rmdir) && len(batch)+len(results) > 0 {
				break
			}
			for _, k := range keys {
				touched[k] = true
			}
			e, err := w.ready(ctx, i)
			if err != nil {
				return w.stop(err)
			}
			if e != nil {
				results = append(results, *e)
			} else {
				batch = append(batch, i)
			}
		}
		if len(results) > 0 {
			if err := w.put(results...); err != nil {
				return w.stop(err)
			}
		}
		if len(batch) == 0 {
			continue
		}
		if err := w.put(entry{Next: batch}); err != nil {
			return w.stop(err)
		}
		if err := w.group(batch, func(k int) (entry, error) { return w.step(k) }); err != nil {
			return w.stop(err)
		}
		if w.Tell != nil {
			w.Tell(i, len(w.Steps))
		}
	}
	if err := w.rescue(); err != nil {
		return w.stop(err)
	}
	w.State, w.Ended = Done, time.Now()
	return w.note()
}

// group does several announced steps and writes the results at once.
func (w *Work) group(batch []int, do func(int) (entry, error)) error {
	results, dirs := []entry{}, map[string]bool{}
	var stop error
	for _, k := range batch {
		e, err := do(k)
		if err != nil {
			if stop = err; e.N == 0 {
				break
			}
		}
		results = append(results, e)
		s := w.Steps[k]
		dirs[path.Dir(s.To)] = true
		if s.From != "" {
			dirs[path.Dir(s.From)] = true
		}
		if stop != nil {
			break
		}
	}
	for d := range dirs {
		if f, err := w.tree.Root().Open(d); err == nil {
			_ = f.Sync()
			_ = f.Close()
		}
	}
	if len(results) > 0 {
		if err := w.put(results...); err != nil && stop == nil {
			stop = err
		}
	}
	return stop
}

func (w *Work) stop(err error) error {
	if w.State = Stopped; w.turned {
		w.State = Backing
	}
	w.Why, w.Ended = tree.Reason(err), time.Now()
	_ = w.note()
	return errors.New(w.Why)
}

// fatal reports troubles that all following steps would have as well.
func fatal(err error) bool {
	r := tree.Reason(err)
	return r == "the disk is full" || r == "the disk can only be read"
}

func fail(i int, why string) *entry { return &entry{N: i + 1, S: "fail", Why: why} }

// ready checks, before a step is announced, that everything is as the plan saw it.
func (w *Work) ready(ctx context.Context, i int) (*entry, error) {
	s := w.Steps[i]
	at, err := w.tree.Stat(s.To)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(i, tree.Reason(err)), nil
	}
	switch s.Do {
	case mkdir:
		if exists && at.IsDir() {
			return &entry{N: i + 1, S: "same"}, nil
		} else if exists {
			return fail(i, "there is a file with this name"), nil
		}
	case rmdir:
		if !exists || !at.IsDir() || !w.empty(s.To) {
			return &entry{N: i + 1, S: "same"}, nil
		}
		if w.Steps[i].Mode != at.Mode().Perm() {
			w.Steps[i].Mode = at.Mode().Perm()
		}
	case create:
		if exists {
			return fail(i, "the name was taken in the meantime"), nil
		}
	case replace:
		if !exists {
			return fail(i, "the file is not there any more"), nil
		}
		if !at.Mode().IsRegular() || at.Size() != s.Size || at.ModTime().UnixNano() != s.Time {
			return fail(i, "the file was changed after the plan was made"), nil
		}
	case move:
		if never, fixed, _ := w.tree.Says(s.From); never || fixed {
			return fail(i, "a folder rule keeps this file where it is"), nil
		}
		st, err := w.tree.Stat(s.From)
		if err != nil {
			return fail(i, tree.Reason(err)), nil
		}
		if !st.Mode().IsRegular() || st.Size() != s.Size || st.ModTime().UnixNano() != s.Time {
			return fail(i, "the file was changed after the plan was made"), nil
		}
		if exists && !os.SameFile(st, at) {
			return fail(i, "the name was taken in the meantime"), nil
		}
		if s.Twin != "" {
			a, err := w.tree.Sum(ctx, s.From)
			if err != nil {
				return fail(i, tree.Reason(err)), ctx.Err()
			}
			b, err := w.tree.Sum(ctx, s.Twin)
			if err != nil || a != s.Sum || b != s.Sum {
				return fail(i, "the two files are not the same any more"), ctx.Err()
			}
		}
	}
	return nil, nil
}

func (w *Work) empty(d string) bool {
	f, err := w.tree.Root().Open(d)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	_, err = f.Readdirnames(1)
	return err == io.EOF
}

func (w *Work) step(i int) (entry, error) {
	if err := w.hook("before", i); err != nil {
		return w.became(i, err)
	}
	s := w.Steps[i]
	var err error
	switch s.Do {
	case mkdir:
		err = w.tree.Root().Mkdir(s.To, s.Mode)
	case rmdir:
		err = w.tree.Root().Remove(s.To)
	case move:
		err = w.rename(s.From, s.To, i)
	case create:
		err = w.create(i, s.To, filepath.Join(w.dir, s.Body), s.Mode, time.Time{}, false)
	case replace:
		if err = w.keep(i); err == nil {
			err = w.create(i, s.To, filepath.Join(w.dir, s.Body), w.modeOf(s.To), time.Time{}, true)
		}
	}
	if err != nil {
		return w.became(i, err)
	}
	return entry{N: i + 1, S: "done"}, w.hook("after", i)
}

func (w *Work) modeOf(p string) fs.FileMode {
	if st, err := w.tree.Stat(p); err == nil {
		return st.Mode().Perm()
	}
	return 0o644
}

func (w *Work) became(i int, err error) (entry, error) {
	if _, ok := err.(crash); ok || fatal(err) {
		return entry{}, err
	}
	if w.Steps[i].Do == rmdir {
		return entry{N: i + 1, S: "same"}, nil
	}
	return entry{N: i + 1, S: "fail", Why: tree.Reason(err)}, nil
}

// crash is what tests use to end the program at a certain point.
type crash struct{}

func (crash) Error() string { return "crash" }

// rename never replaces anything.
func (w *Work) rename(from, to string, i int) error {
	r := w.tree.Root()
	st, err := w.tree.Stat(from)
	if err != nil {
		return err
	}
	a, err := r.Open(path.Dir(from))
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	if _, err := w.tree.Stat(path.Dir(to)); err != nil {
		return err
	}
	b, err := r.Open(path.Dir(to))
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	if err = exclusive(int(a.Fd()), path.Base(from), int(b.Fd()), path.Base(to)); err != errNoWay {
		return err
	}
	return w.linked(from, to, st, i)
}

// linked is the way for disks that cannot rename without replacing.
func (w *Work) linked(from, to string, st fs.FileInfo, i int) error {
	r := w.tree.Root()
	if st.Mode().IsRegular() {
		err := r.Link(from, to)
		if err == nil {
			if err := w.hook("linked", i); err != nil {
				return err
			}
			return r.Remove(from)
		}
		if errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	if _, err := r.Lstat(to); err == nil {
		return fs.ErrExist
	}
	return r.Rename(from, to)
}

func (w *Work) short(i int) string {
	return path.Join(path.Dir(w.Steps[i].To), fmt.Sprintf("%s%s-n%d", names.Mine, w.ID, i+1))
}

func (w *Work) kept(i int) string { return filepath.Join(w.dir, "kept", fmt.Sprint(i+1)) }

// create writes a file under a short-lived name first, so that nobody ever sees half of it.
func (w *Work) create(i int, to, body string, mode fs.FileMode, when time.Time, over bool) error {
	r, tmp := w.tree.Root(), w.short(i)
	_ = r.Remove(tmp)
	in, err := os.Open(body)
	if err != nil {
		return fmt.Errorf("the new contents are missing: %s", tree.Reason(err))
	}
	defer func() { _ = in.Close() }()
	f, err := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, in)
	if err == nil {
		err = w.hook("written", i)
	}
	if _, ok := err.(crash); ok {
		_ = f.Close()
		return err
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && over {
		_ = r.Chmod(tmp, mode)
	}
	if err == nil && !when.IsZero() {
		_ = r.Chtimes(tmp, when, when)
	}
	if err == nil {
		if over {
			err = r.Rename(tmp, to)
		} else {
			err = w.rename(tmp, to, i)
		}
	}
	if _, ok := err.(crash); err != nil && !ok {
		_ = r.Remove(tmp)
	}
	return err
}

// keep puts a copy of a file that is about to be replaced into the records.
func (w *Work) keep(i int) error {
	s := w.Steps[i]
	f, st, err := w.tree.OpenFile(s.To)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if st.Size() != s.Size || st.ModTime().UnixNano() != s.Time {
		return errors.New("the file was changed after the plan was made")
	}
	if err := os.MkdirAll(filepath.Dir(w.kept(i)), 0o700); err != nil {
		return err
	}
	o, err := os.OpenFile(w.kept(i)+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(o, f)
	if err == nil {
		err = w.hook("keeping", i)
	}
	if err == nil && n != s.Size {
		err = errors.New("the file was changed at this moment")
	}
	if err == nil {
		err = o.Sync()
	}
	if e := o.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(w.kept(i)+".new", w.kept(i))
	}
	if err != nil {
		return err
	}
	syncDir(filepath.Dir(w.kept(i)))
	return nil
}

func (w *Work) sum(p string) string { s, _ := w.tree.Sum(context.Background(), p); return s }

// settle finds out what became of steps that were announced before a crash.
func (w *Work) settle() error {
	out := []entry{}
	r := w.tree.Root()
	for _, i := range w.open {
		if w.Results[i].S != "" {
			continue
		}
		s, done := w.Steps[i], false
		at, errTo := w.tree.Stat(s.To)
		switch s.Do {
		case mkdir:
			done = errTo == nil && at.IsDir()
		case rmdir:
			done = errors.Is(errTo, fs.ErrNotExist)
		case move:
			from, errFrom := w.tree.Stat(s.From)
			if errTo == nil && errFrom == nil && os.SameFile(from, at) {
				if err := r.Remove(s.From); err != nil {
					return err
				}
				errFrom = fs.ErrNotExist
			}
			done = errTo == nil && errors.Is(errFrom, fs.ErrNotExist)
		case create, replace:
			_ = r.Remove(w.short(i))
			done = errTo == nil && w.sum(s.To) == s.Sum
		}
		if done {
			out = append(out, entry{N: i + 1, S: "done"})
		}
	}
	for _, i := range w.undoing {
		if w.Results[i].U != "" {
			continue
		}
		s, done := w.Steps[i], false
		at, errTo := w.tree.Stat(s.To)
		switch s.Do {
		case mkdir:
			done = errors.Is(errTo, fs.ErrNotExist)
		case rmdir:
			done = errTo == nil
		case move:
			from, errFrom := w.tree.Stat(s.From)
			if errTo == nil && errFrom == nil && os.SameFile(from, at) {
				if err := r.Remove(s.To); err != nil {
					return err
				}
				errTo = fs.ErrNotExist
			}
			done = errFrom == nil && errors.Is(errTo, fs.ErrNotExist)
		case create:
			done = errors.Is(errTo, fs.ErrNotExist)
		case replace:
			_ = r.Remove(w.short(i))
			done = errTo == nil && w.sum(s.To) == sumOf(w.kept(i))
		}
		if done {
			out = append(out, entry{N: i + 1, U: "done"})
		}
	}
	w.open, w.undoing = nil, nil
	if len(out) == 0 {
		return nil
	}
	return w.put(out...)
}

func sumOf(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return "missing"
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "missing"
	}
	return hex.EncodeToString(h.Sum(nil))
}

// rescue gives files their old name back that could not leave their short-lived one.
func (w *Work) rescue() error {
	for i, s := range w.Steps {
		if s.Do != move || s.Home != s.From || s.Home == "" {
			continue
		}
		st, err := w.tree.Stat(s.To)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		// after a crash in the middle, both names may exist
		if to := w.lost[s.To]; to != "" {
			if x, err := w.tree.Stat(to); err == nil && os.SameFile(x, st) {
				if err := w.tree.Root().Remove(s.To); err != nil {
					return err
				}
				continue
			}
		}
		for n := 1; n < 10000; n++ {
			to := s.Home
			if n > 1 {
				to = names.Numbered(s.Home, n)
			}
			if _, err := w.tree.Stat(to); err == nil {
				continue
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := w.put(entry{Lost: s.To, At: to}); err != nil {
				return err
			}
			if err := w.rename(s.To, to, i); errors.Is(err, fs.ErrExist) {
				continue
			} else if err != nil {
				return err
			}
			break
		}
	}
	// where they are now belongs to the last step of each
	out := []entry{}
	for i, s := range w.Steps {
		if at := w.lost[s.To]; w.turned && s.Do == move && s.Home == s.From && at != "" && at != s.From && w.Results[i].U == "left" && w.Results[i].At == "" {
			out = append(out, entry{N: i + 1, U: "left", Why: w.Results[i].Not, At: at})
		}
		if s.Do == move && s.Home != "" && s.Home != s.From {
			if at := w.lost[s.From]; at != "" && w.Results[i].At != at {
				if w.turned {
					continue
				}
				out = append(out, entry{N: i + 1, S: "fail", Why: w.Results[i].Why, At: at})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return w.put(out...)
}

// TakeBack undoes everything that was done, the last step first. It can be interrupted and repeated.
func (w *Work) TakeBack(ctx context.Context) error {
	if w.Gone {
		return errors.New("the records of this run were removed, so it cannot be taken back")
	}
	if err := w.settle(); err != nil {
		return w.stop(err)
	}
	if !w.turned {
		if err := w.put(entry{Turn: true}); err != nil {
			return w.stop(err)
		}
	}
	w.State, w.Why = Backing, ""
	if err := w.note(); err != nil {
		return w.stop(err)
	}
	for i := len(w.Steps) - 1; i >= 0; {
		if ctx.Err() != nil {
			return w.stop(errors.New("it was stopped by you"))
		}
		batch, results, touched := []int{}, []entry{}, map[string]bool{}
		for ; i >= 0 && len(batch)+len(results) < together; i-- {
			s := w.Steps[i]
			if w.Results[i].S != "done" || w.Results[i].U != "" {
				continue
			}
			keys := []string{names.Key(s.To)}
			if s.From != "" {
				keys = append(keys, names.Key(s.From))
			}
			if (touched[keys[0]] || len(keys) > 1 && touched[keys[1]] || s.Do == mkdir) && len(batch)+len(results) > 0 {
				break
			}
			for _, k := range keys {
				touched[k] = true
			}
			if why, there := w.stays(i); there {
				results = append(results, entry{N: i + 1, U: "done"})
			} else if why != "" {
				results = append(results, entry{N: i + 1, U: "left", Why: why})
			} else {
				batch = append(batch, i)
			}
		}
		if len(results) > 0 {
			if err := w.put(results...); err != nil {
				return w.stop(err)
			}
		}
		if len(batch) == 0 {
			continue
		}
		if err := w.put(entry{Undo: batch}); err != nil {
			return w.stop(err)
		}
		if err := w.group(batch, w.unstep); err != nil {
			return w.stop(err)
		}
		if w.Tell != nil {
			w.Tell(len(w.Steps)-i-1, len(w.Steps))
		}
	}
	if err := w.rescue(); err != nil {
		return w.stop(err)
	}
	w.State, w.Ended = Back, time.Now()
	return w.note()
}

// stays says why a step cannot be taken back, or that this has already happened.
func (w *Work) stays(i int) (why string, already bool) {
	s := w.Steps[i]
	at, err := w.tree.Stat(s.To)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return tree.Reason(err), false
	}
	there := err == nil
	switch s.Do {
	case mkdir:
		if !there {
			return "", true
		} else if !at.IsDir() || !w.empty(s.To) {
			return "other files are in this folder now", false
		}
	case rmdir:
		if there {
			return "", true
		}
	case move:
		if home := w.lost[s.To]; !there && home != "" {
			if home == s.From {
				return "", true
			}
			return "the old name was taken; the file is at “" + home + "”", false
		}
		if !there {
			return "the file is not at its new place any more", false
		}
		if !at.Mode().IsRegular() {
			return "something else stands at the new place now", false
		}
		if from, err := w.tree.Stat(s.From); err == nil && !os.SameFile(from, at) {
			return "the old name is taken by another file now", false
		}
	case create:
		if !there {
			return "", true
		} else if !at.Mode().IsRegular() || w.sum(s.To) != s.Sum {
			return "the new file was changed since, so it stays", false
		}
	case replace:
		if !there {
			return "", false
		}
		x := w.sum(s.To)
		if x != "" && x == sumOf(w.kept(i)) {
			return "", true
		} else if x != s.Sum {
			return "the file was changed since, so it stays; the old one can be saved from this page", false
		}
	}
	return "", false
}

func (w *Work) unstep(i int) (entry, error) {
	if err := w.hook("before", i); err != nil {
		return w.left(i, err)
	}
	s := w.Steps[i]
	var err error
	switch s.Do {
	case mkdir:
		err = w.tree.Root().Remove(s.To)
	case rmdir:
		if err = w.tree.Root().MkdirAll(s.To, 0o755); err == nil && s.Mode != 0 {
			_ = w.tree.Root().Chmod(s.To, s.Mode)
		}
	case move:
		if d := path.Dir(s.From); d != "." {
			if _, e := w.tree.Stat(d); errors.Is(e, fs.ErrNotExist) {
				if err = w.tree.Root().MkdirAll(d, 0o755); err != nil {
					break
				}
			}
		}
		err = w.rename(s.To, s.From, i)
	case create:
		err = w.tree.Root().Remove(s.To)
	case replace:
		err = w.create(i, s.To, w.kept(i), w.modeOf(s.To), time.Unix(0, s.Time), true)
	}
	if err != nil {
		return w.left(i, err)
	}
	return entry{N: i + 1, U: "done"}, w.hook("after", i)
}

func (w *Work) left(i int, err error) (entry, error) {
	if _, ok := err.(crash); ok || fatal(err) {
		return entry{}, err
	}
	return entry{N: i + 1, U: "left", Why: tree.Reason(err)}, nil
}

// Contents prepares the new files of a plan in the folder of the run.
func contents(dir string, cs []job.Change, t *job.Table, store func(string) (string, error)) error {
	if err := os.MkdirAll(filepath.Join(dir, "new"), 0o700); err != nil {
		return err
	}
	for i := range cs {
		c := &cs[i]
		if c.Do == job.Move {
			continue
		}
		var b []byte
		var err error
		if c.Body == job.Rendered {
			if t == nil {
				return errors.New("the table of this plan is missing")
			}
			b, err = t.Render(c.To)
		} else {
			var p string
			if p, err = store(c.Body); err == nil {
				b, err = os.ReadFile(p)
			}
		}
		if err != nil {
			return err
		}
		if len(b) > doc.Largest*4 {
			return errors.New("a new file would be too large")
		}
		c.Body = path.Join("new", fmt.Sprint(c.N))
		if err := write(filepath.Join(dir, "new", fmt.Sprint(c.N)), b); err != nil {
			return err
		}
		h := sha256.Sum256(b)
		c.Sum = hex.EncodeToString(h[:])
	}
	return nil
}
