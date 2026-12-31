package work

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
)

var day = time.Date(2025, 3, 14, 9, 0, 0, 0, time.UTC)

// folder makes a folder with files. A name that ends with / is an empty folder.
func folder(t *testing.T, files map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for p, c := range files {
		full := filepath.Join(d, p)
		if strings.HasSuffix(p, "/") {
			must(t, os.MkdirAll(full, 0o755))
			continue
		}
		must(t, os.MkdirAll(filepath.Dir(full), 0o755))
		must(t, os.WriteFile(full, []byte(c), 0o644))
		must(t, os.Chtimes(full, day, day))
	}
	return d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// state is everything in a folder, with contents and times of files.
func state(t *testing.T, d string) string {
	t.Helper()
	out := []string{}
	must(t, filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		r, _ := filepath.Rel(d, p)
		if e.IsDir() {
			out = append(out, r+"/")
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		st, _ := os.Stat(p)
		out = append(out, fmt.Sprintf("%s=%s@%d", r, b, st.ModTime().Unix()))
		return nil
	}))
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func list(t *testing.T, d string) string {
	s := []string{}
	for _, l := range strings.Split(state(t, d), "\n") {
		s = append(s, l[:strings.LastIndexAny(l, "@/")])
	}
	return strings.Join(s, " ")
}

// moves is a plan made by hand: from, to, from, to …
func moves(t *testing.T, s *Store, d string, tidy bool, extra []job.Change, bodies map[string]string, ps ...string) *Saved {
	t.Helper()
	p := &job.Plan{Job: job.Job{Kind: "sort", Title: "By hand", Sort: &job.Sort{Rest: "x", Tidy: tidy}}}
	for i := 0; i < len(ps); i += 2 {
		st, err := os.Stat(filepath.Join(d, ps[i]))
		must(t, err)
		p.Changes = append(p.Changes, job.Change{Do: job.Move, From: ps[i], To: ps[i+1], On: true, Size: st.Size(), Time: st.ModTime().UnixNano()})
	}
	draft, err := s.Draft()
	must(t, err)
	for _, c := range extra {
		if c.Do == job.Replace {
			st, err := os.Stat(filepath.Join(d, c.To))
			must(t, err)
			c.Size, c.Time = st.Size(), st.ModTime().UnixNano()
		}
		c.Body, err = draft.Keep(c.To, []byte(bodies[c.To]))
		must(t, err)
		c.On = true
		p.Changes = append(p.Changes, c)
	}
	for i := range p.Changes {
		p.Changes[i].N, p.Changes[i].Was = i+1, p.Changes[i].To
	}
	v, err := s.Save(draft, d, "", p)
	must(t, err)
	return v
}

func example(t *testing.T) (string, func(*Store) *Saved) {
	d := folder(t, map[string]string{"a": "A", "b": "B", "one": "1", "two": "2", "three": "3", "old/deep/x.txt": "x", "Case.txt": "c", "table.csv": "before", "stay": "s"})
	return d, func(s *Store) *Saved {
		return moves(t, s, d, true, []job.Change{{Do: job.Make, To: "new/letter.txt"}, {Do: job.Replace, To: "table.csv"}},
			map[string]string{"new/letter.txt": "Dear", "table.csv": "after"},
			"a", "b", "b", "a", "one", "two", "two", "three", "three", "one", "old/deep/x.txt", "new/sub/x.txt", "Case.txt", "case.txt")
	}
}

const after = "a=B b=A case.txt=c new new/letter.txt=Dear new/sub new/sub/x.txt=x one=3 stay=s table.csv=after three=2 two=1"

func TestRunAndTakeBack(t *testing.T) {
	d, plan := example(t)
	before := state(t, d)
	s := &Store{t.TempDir()}
	w, err := s.Start(context.Background(), plan(s), nil, "")
	must(t, err)
	must(t, w.Do(context.Background()))
	if got := strings.TrimPrefix(list(t, d), ". "); got != after || w.Bad != 0 || w.Good != 9 || w.State != Done {
		t.Fatalf("good %d, bad %d\n%s\n%s", w.Good, w.Bad, got, after)
	}
	w.Close()
	w, err = s.Open(w.ID, nil)
	must(t, err)
	must(t, w.TakeBack(context.Background()))
	w.Close()
	if got := state(t, d); got != before {
		t.Fatalf("not the same as before:\n%s\n---\n%s", got, before)
	}
	if r := s.Runs(); len(r) != 1 || r[0].State != Back {
		t.Fatalf("%+v", r)
	}
}

// The computer fails at every point of a run and of taking it back. Afterwards the
// run can always be finished, and can always be taken back completely.
func TestCrashEverywhere(t *testing.T) {
	ctx := context.Background()
	crashAt := func(n int) func(string, int) error {
		k := 0
		return func(string, int) error {
			if k++; k == n {
				return crash{}
			}
			return nil
		}
	}
	points := 0
	for n := 1; ; n++ {
		ended := false
		for _, goOn := range []bool{true, false} {
			d, plan := example(t)
			before := state(t, d)
			s := &Store{t.TempDir()}
			w, err := s.Start(ctx, plan(s), nil, "")
			must(t, err)
			w.Hook = crashAt(n)
			err = w.Do(ctx)
			w.Close()
			if err == nil {
				ended = true
				break
			}
			points++
			if goOn {
				w, err = s.Open(w.ID, nil)
				must(t, err)
				must(t, w.Do(ctx))
				if got := strings.TrimPrefix(list(t, d), ". "); got != after || w.Bad != 0 {
					t.Fatalf("point %d, going on: %d failed\n%s", n, w.Bad, got)
				}
				w.Close()
			}
			// and now back, failing at a point that changes with n
			w, err = s.Open(w.ID, nil)
			must(t, err)
			w.Hook = crashAt(1 + n%23)
			_ = w.TakeBack(ctx)
			w.Close()
			w, err = s.Open(w.ID, nil)
			must(t, err)
			must(t, w.TakeBack(ctx))
			w.Close()
			if got := state(t, d); got != before {
				t.Fatalf("point %d (goOn %v), taking back:\n%s\n---\n%s", n, goOn, got, before)
			}
		}
		if ended {
			break
		}
	}
	if points < 40 {
		t.Fatalf("only %d points", points)
	}
}

// Every point of taking back, after a complete run.
func TestCrashWhileTakingBack(t *testing.T) {
	ctx := context.Background()
	for n := 1; ; n++ {
		d, plan := example(t)
		before := state(t, d)
		s := &Store{t.TempDir()}
		w, err := s.Start(ctx, plan(s), nil, "")
		must(t, err)
		must(t, w.Do(ctx))
		k := 0
		w.Hook = func(string, int) error {
			if k++; k == n {
				return crash{}
			}
			return nil
		}
		err = w.TakeBack(ctx)
		w.Close()
		if err == nil {
			if n < 20 {
				t.Fatalf("only %d points", n)
			}
			return
		}
		w, err = s.Open(w.ID, nil)
		must(t, err)
		if w.turned && w.Do(ctx) == nil {
			t.Fatal("a run that is being taken back went on")
		}
		must(t, w.TakeBack(ctx))
		w.Close()
		if got := state(t, d); got != before {
			t.Fatalf("point %d:\n%s\n---\n%s", n, got, before)
		}
	}
}

// Random permutations of names, with random crashes, on a disk that cannot rename exclusively as well.
func TestRandomSwaps(t *testing.T) {
	ctx, r := context.Background(), rand.New(rand.NewSource(7))
	for round := range 40 {
		files, ns := map[string]string{}, []string{}
		for i := range 12 {
			n := fmt.Sprintf("d%d/f%d", i%3, i)
			files[n], ns = fmt.Sprint(i), append(ns, n)
		}
		d := folder(t, files)
		before := state(t, d)
		perm, args := r.Perm(len(ns)), []string{}
		for i, p := range perm {
			if i != p {
				args = append(args, ns[i], ns[p])
			}
		}
		s := &Store{t.TempDir()}
		w, err := s.Start(ctx, moves(t, s, d, false, nil, nil, args...), nil, "")
		must(t, err)
		n, k := 1+r.Intn(30), 0
		w.Hook = func(string, int) error {
			if k++; k == n {
				return crash{}
			}
			return nil
		}
		_ = w.Do(ctx)
		w.Close()
		w, err = s.Open(w.ID, nil)
		must(t, err)
		must(t, w.Do(ctx))
		for i, p := range perm {
			if b, _ := os.ReadFile(filepath.Join(d, ns[p])); string(b) != fmt.Sprint(i) {
				t.Fatalf("round %d: %s holds %q instead of %d", round, ns[p], b, i)
			}
		}
		must(t, w.TakeBack(ctx))
		w.Close()
		if got := state(t, d); got != before {
			t.Fatalf("round %d:\n%s", round, got)
		}
	}
}

// Disks without an exclusive rename: a second name is made and the first one removed.
func TestLinkedRename(t *testing.T) {
	for _, stop := range []bool{false, true} {
		d := folder(t, map[string]string{"a": "A", "c": "C"})
		s := &Store{t.TempDir()}
		w, err := s.Start(context.Background(), moves(t, s, d, false, nil, nil, "a", "b"), nil, "")
		must(t, err)
		st, _ := w.tree.Stat("a")
		if err := w.linked("a", "c", st, 0); !errors.Is(err, fs.ErrExist) {
			t.Fatal("a taken name was replaced", err)
		}
		must(t, w.put(entry{Next: []int{0}}))
		if stop {
			w.Hook = func(p string, _ int) error {
				if p == "linked" {
					return crash{}
				}
				return nil
			}
		}
		if err := w.linked("a", "b", st, 0); (err != nil) != stop {
			t.Fatal(err)
		}
		w.Close()
		w, err = s.Open(w.ID, nil)
		must(t, err)
		must(t, w.Do(context.Background()))
		w.Close()
		if got := list(t, d); got != ". b=A c=C" {
			t.Fatal(got)
		}
	}
}

func TestChangedInBetween(t *testing.T) {
	d := folder(t, map[string]string{"edited": "1", "gone": "2", "blocked": "3", "fine": "4", "dir": "5", "swap1": "x", "swap2": "y"})
	s := &Store{t.TempDir()}
	v := moves(t, s, d, false, []job.Change{{Do: job.Replace, To: "dir"}}, map[string]string{"dir": "new"}, "edited", "n/edited", "gone", "n/gone", "blocked", "n/blocked", "fine", "n/fine", "swap1", "swap2", "swap2", "swap1")
	w, err := s.Start(context.Background(), v, nil, "")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(d, "edited"), []byte("a person wrote more"), 0o644))
	must(t, os.Remove(filepath.Join(d, "gone")))
	must(t, os.Mkdir(filepath.Join(d, "n"), 0o755))
	must(t, os.WriteFile(filepath.Join(d, "n/blocked"), []byte("somebody else"), 0o644))
	must(t, os.WriteFile(filepath.Join(d, "dir"), []byte("edited too"), 0o644))
	w.Hook = func(p string, i int) error { // while two files swap, one of the names is taken
		if p == "before" && w.Steps[i].Home != "" && w.Steps[i].Home != w.Steps[i].From {
			return os.WriteFile(filepath.Join(d, w.Steps[i].To), []byte("thief"), 0o644)
		}
		return nil
	}
	must(t, w.Do(context.Background()))
	w.Close()
	got := list(t, d)
	for _, want := range []string{"edited=a person wrote more", "blocked=3", "n/blocked=somebody else", "n/fine=4", "dir=edited too", "=thief", "=x", "=y"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in %s", want, got)
		}
	}
	if strings.Contains(got, ".onionskin") {
		t.Error("a short-lived name stayed: " + got)
	}
	if w.Bad != 5 || w.Good != 2 {
		t.Errorf("good %d bad %d %+v", w.Good, w.Bad, w.Results)
	}
	w, err = s.Open(w.ID, nil)
	must(t, err)
	must(t, w.TakeBack(context.Background()))
	w.Close()
	got = list(t, d)
	for _, want := range []string{" fine=4", "=thief", "=x", "=y", "n/blocked=somebody else"} {
		if !strings.Contains(got, want) {
			t.Errorf("after taking back %q is missing in %s", want, got)
		}
	}
	if strings.Contains(got, ".onionskin") {
		t.Error("a short-lived name stayed: " + got)
	}
}

func TestTakeBackKeepsWork(t *testing.T) {
	ctx := context.Background()
	d := folder(t, map[string]string{"t.csv": "old", "m": "1", "n": "2"})
	s := &Store{t.TempDir()}
	w, err := s.Start(ctx, moves(t, s, d, false, []job.Change{{Do: job.Make, To: "letters/a.txt"}, {Do: job.Make, To: "letters/b.txt"}, {Do: job.Replace, To: "t.csv"}}, map[string]string{"letters/a.txt": "a", "letters/b.txt": "b", "t.csv": "new"}, "m", "z/m", "n", "z/n"), nil, "")
	must(t, err)
	must(t, w.Do(ctx))
	w.Close()
	must(t, os.WriteFile(filepath.Join(d, "letters/a.txt"), []byte("a, finished by hand"), 0o644))
	must(t, os.WriteFile(filepath.Join(d, "t.csv"), []byte("new, edited"), 0o644))
	must(t, os.WriteFile(filepath.Join(d, "z/m"), []byte("edited after the move"), 0o644))
	must(t, os.WriteFile(filepath.Join(d, "n"), []byte("a new file with the old name"), 0o644))
	w, err = s.Open(w.ID, nil)
	must(t, err)
	must(t, w.TakeBack(ctx))
	i := len(w.Steps) - 1
	p, name, ok := w.Old(i)
	b, _ := os.ReadFile(p)
	if !ok || name != "t.csv" || string(b) != "old" {
		t.Error("the replaced file cannot be saved", ok, name, string(b))
	}
	w.Close()
	if got := list(t, d); got != ". letters letters/a.txt=a, finished by hand m=edited after the move n=a new file with the old name t.csv=new, edited z z/n=2" {
		t.Error(got)
	}
	must(t, s.Forget(w.ID))
	w, err = s.Look(w.ID)
	must(t, err)
	if _, _, ok := w.Old(i); ok || !w.Gone {
		t.Error("the kept copy is still there")
	}
}

func TestFullDiskAndRights(t *testing.T) {
	ctx := context.Background()
	d, plan := example(t)
	before := state(t, d)
	s := &Store{t.TempDir()}
	w, err := s.Start(ctx, plan(s), nil, "")
	must(t, err)
	w.Hook = func(p string, _ int) error {
		if p == "written" {
			return &fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}
		}
		return nil
	}
	err = w.Do(ctx)
	if err == nil || !strings.Contains(err.Error(), "disk is full") || w.State != Stopped {
		t.Fatal(err, w.State)
	}
	if strings.Contains(list(t, d), ".onionskin") {
		t.Error("half a file stayed")
	}
	w.Close()
	w, err = s.Open(w.ID, nil)
	must(t, err)
	must(t, w.TakeBack(ctx))
	w.Close()
	if got := state(t, d); got != before {
		t.Fatal(got)
	}
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		return
	}
	d = folder(t, map[string]string{"closed/a": "1", "open/b": "2"})
	must(t, os.Chmod(filepath.Join(d, "closed"), 0o555))
	defer func() { _ = os.Chmod(filepath.Join(d, "closed"), 0o755) }()
	w, err = s.Start(ctx, moves(t, s, d, false, nil, nil, "closed/a", "n/a", "open/b", "n/b"), nil, "")
	must(t, err)
	must(t, w.Do(ctx))
	w.Close()
	if w.Bad != 1 || w.Good != 1 || !strings.Contains(fmt.Sprint(w.Results), "no right") {
		t.Errorf("%+v", w.Results)
	}
}

func TestOneRunAtATime(t *testing.T) {
	d := folder(t, map[string]string{"a": "1", "b": "2"})
	s, other := &Store{t.TempDir()}, &Store{t.TempDir()}
	v := moves(t, s, d, false, nil, nil, "a", "x/a")
	w, err := s.Start(context.Background(), v, nil, "")
	must(t, err)
	if runtime.GOOS != "windows" {
		if _, err := other.Start(context.Background(), moves(t, other, d, false, nil, nil, "b", "x/b"), nil, ""); err != ErrBusy {
			t.Errorf("two programs worked in one folder: %v", err)
		}
	}
	w.Close()
	if _, err := s.Start(context.Background(), v, nil, ""); err == nil {
		t.Error("a plan was carried out twice")
	}
}

// Rules hold even when a plan was made before they came.
func TestRulesAtTheRun(t *testing.T) {
	d := folder(t, map[string]string{"a": "1", "b": "2"})
	s := &Store{t.TempDir()}
	w, err := s.Start(context.Background(), moves(t, s, d, false, nil, nil, "a", "x/a", "b", "x/b"), []tree.Rule{{Match: "a", Say: "read"}}, "")
	must(t, err)
	must(t, w.Do(context.Background()))
	w.Close()
	if got := list(t, d); got != ". a=1 x x/b=2" {
		t.Error(got)
	}
}

// Links that appear after the plan was made do not lead out of the folder.
func TestLinkAppears(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need special rights")
	}
	outside := folder(t, map[string]string{"theirs": "secret"})
	d := folder(t, map[string]string{"a": "1", "sub/b": "2"})
	s := &Store{t.TempDir()}
	w, err := s.Start(context.Background(), moves(t, s, d, false, []job.Change{{Do: job.Make, To: "n/new.txt"}}, map[string]string{"n/new.txt": "x"}, "a", "n/a", "sub/b", "c"), nil, "")
	must(t, err)
	must(t, os.Symlink(outside, filepath.Join(d, "n")))
	must(t, os.Rename(filepath.Join(d, "sub"), filepath.Join(d, "real")))
	must(t, os.Symlink("real", filepath.Join(d, "sub")))
	must(t, w.Do(context.Background()))
	w.Close()
	if list(t, outside) != ". theirs=secret" || w.Good != 0 {
		t.Error("something was written outside", list(t, outside), w.Good)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "real/b")); string(b) != "2" {
		t.Error("a file behind a link was moved")
	}
}

func TestDecisions(t *testing.T) {
	d := folder(t, map[string]string{"a": "1", "b": "2", "c": "3"})
	s := &Store{t.TempDir()}
	v := moves(t, s, d, false, nil, nil, "a", "x", "b", "c", "c", "y")
	no, to := false, "deep/a"
	must(t, v.Decide(Mark{N: 3, On: &no}))
	must(t, v.Decide(Mark{N: 1, To: &to, By: "you"}))
	for _, bad := range []string{"../out", "/etc/x", "a", "CON", "x/../../y", ""} {
		if v.Decide(Mark{N: 1, To: &bad}) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	v.Close()
	v, err := s.Plan(v.ID)
	must(t, err)
	if v.On != 2 || v.Plan.Changes[0].To != to || v.Plan.Changes[2].On {
		t.Fatalf("%+v", v.Plan.Changes)
	}
	w, err := s.Start(context.Background(), v, nil, "")
	must(t, err)
	must(t, w.Do(context.Background()))
	w.Close()
	// c stays, so b cannot take its name
	if got := list(t, d); got != ". c=3 c (2)=2 deep deep/a=1" && got != ". c (2)=2 c=3 deep deep/a=1" {
		t.Error(got)
	}
}
