package local

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/diff"
	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
	"github.com/imranbru99/openwork-alternative-source-code/internal/home"
	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/link"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/work"
)

func (s *Server) routes(page func(string, func(rq) error)) {
	page("GET /{$}", s.first)
	page("GET /choose", func(c rq) error {
		at, up, ds, err := subfolders(c.f("dir"))
		if err != nil {
			return err
		}
		sub := []row{}
		for _, d := range ds {
			sub = append(sub, row{"Name": d, "Dir": filepath.Join(at, d)})
		}
		return s.render(c, "choose", row{"Title": "Choose a folder", "At": at, "Up": up, "Sub": sub})
	})
	page("POST /choose", func(c rq) error {
		f, err := s.addFolder(c.f("dir"))
		if err != nil {
			return err
		}
		return s.go_(c, "/folder/"+f.ID, "")
	})
	page("GET /folder/{id}", s.showFolder)
	page("POST /folder/{id}", s.setFolder)
	page("GET /job", s.jobForm)
	page("POST /job", s.jobStart)
	page("GET /recipes", func(c rq) error {
		s.mu.Lock()
		d := row{"Title": "Recipes", "Own": slices.Clone(s.conf.Recipes), "Folders": slices.Clone(s.conf.Folders)}
		s.mu.Unlock()
		return s.render(c, "recipes", d)
	})
	page("POST /recipe/{id}", s.recipe)
	page("GET /task/{id}", func(c rq) error {
		s.mu.Lock()
		t := s.tasks[c.R.PathValue("id")]
		s.mu.Unlock()
		if t == nil {
			return fs.ErrNotExist
		}
		l := t.look()
		if c.f("json") != "" {
			answer(c, 200, l)
			return nil
		}
		if e := l["end"].(string); e != "" && l["error"] == "" {
			return s.go_(c, e, "")
		}
		return s.render(c, "task", row{"Title": t.Title, "T": l, "ID": t.ID})
	})
	page("POST /task/{id}/stop", func(c rq) error {
		s.mu.Lock()
		t := s.tasks[c.R.PathValue("id")]
		s.mu.Unlock()
		if t != nil {
			t.cancel()
		}
		return s.go_(c, "/task/"+c.R.PathValue("id"), "")
	})
	page("GET /plan/{id}", s.showPlan)
	page("POST /plan/{id}/mark", s.mark)
	page("GET /plan/{id}/ready", s.ready)
	page("GET /plan/{id}/new/{n}", s.newFile)
	page("POST /plan/{id}/run", s.runPlan)
	page("POST /plan/{id}/discard", func(c rq) error {
		s.drop(c.R.PathValue("id"))
		return s.go_(c, "/", "The plan was thrown away. Nothing was changed.")
	})
	page("GET /run/{id}", s.showRun)
	page("GET /run/{id}/old/{n}", func(c rq) error {
		w, err := s.store.Look(c.R.PathValue("id"))
		if err != nil {
			return err
		}
		n, _ := strconv.Atoi(c.R.PathValue("n"))
		p, name, ok := w.Old(n)
		if !ok {
			return fs.ErrNotExist
		}
		return send(c, p, name)
	})
	page("POST /run/{id}/{do}", s.runDo)
	page("GET /times", func(c rq) error {
		s.mu.Lock()
		d := row{"Title": "Repeated jobs", "Times": slices.Clone(s.conf.Times), "Folders": slices.Clone(s.conf.Folders), "May": s.alone()}
		s.mu.Unlock()
		return s.render(c, "times", d)
	})
	page("POST /times/{id}", s.setTime)
	page("GET /models", func(c rq) error {
		s.mu.Lock()
		d := row{"Title": "Language models", "Own": slices.Clone(s.conf.Models)}
		s.mu.Unlock()
		return s.render(c, "models", d)
	})
	page("POST /models", s.setModel)
	page("GET /team", func(c rq) error {
		s.mu.Lock()
		p := s.pair
		s.mu.Unlock()
		h, _ := os.Hostname()
		return s.render(c, "team", row{"Title": "Team", "Pair": p, "Host": plain.Cut(plain.Line(h), 60)})
	})
	page("POST /team/{do}", s.setTeam)
	s.askRoutes(page)
}

func (s *Server) first(c rq) error {
	s.mu.Lock()
	fs_ := slices.Clone(s.conf.Folders)
	s.mu.Unlock()
	runs, plans := s.store.Runs(), slices.DeleteFunc(s.store.Plans(), func(h work.Head) bool { return h.Run != "" || h.All == 0 })
	open := []work.Run{}
	for _, r := range runs {
		if r.ID != s.running() && (r.State == work.Going || r.State == work.Stopped || r.State == work.Backing) {
			open = append(open, r)
		}
	}
	return s.render(c, "first", row{"Title": "Your folders", "Folders": fs_, "Runs": runs[:min(len(runs), 8)], "Plans": plans[:min(len(plans), 6)], "Open": open, "Kinds": kinds()})
}

func (s *Server) running() string { s.mu.Lock(); defer s.mu.Unlock(); return s.active }

func kinds() (out [][2]string) {
	for _, k := range job.Kinds {
		out = append(out, [2]string{k, job.Titles[k]})
	}
	return
}

func (s *Server) showFolder(c rq) error {
	f, rules, err := s.folder(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	runs := slices.DeleteFunc(s.store.Runs(), func(r work.Run) bool { return r.Folder != f.Dir })
	s.mu.Lock()
	d := row{"Title": filepath.Base(f.Dir), "F": f, "Rules": rules, "Kinds": kinds(), "Runs": runs[:min(len(runs), 10)], "Own": slices.Clone(s.conf.Recipes)}
	s.mu.Unlock()
	return s.render(c, "folder", d)
}

func (s *Server) setFolder(c rq) error {
	id := c.R.PathValue("id")
	do := c.f("do")
	err := s.change(func(cf *home.Config) error {
		i := slices.IndexFunc(cf.Folders, func(f home.Folder) bool { return f.ID == id })
		if i < 0 {
			return fs.ErrNotExist
		}
		f := &cf.Folders[i]
		switch do {
		case "style":
			f.Decimal, f.Order = c.f("decimal"), c.f("order")
			if !slices.Contains([]string{"", ".", ","}, f.Decimal) || !slices.Contains([]string{"", "day", "month"}, f.Order) {
				return oops("Choose one of the possibilities.")
			}
		case "rule":
			r := tree.Rule{Match: strings.TrimSpace(c.f("match")), Say: c.f("say")}
			if err := r.Check(); err != nil {
				return oops(err.Error())
			}
			f.Rules = append(slices.Clone(f.Rules), r)
		case "unrule":
			n, _ := strconv.Atoi(c.f("n"))
			if n < 0 || n >= len(f.Rules) {
				return fs.ErrNotExist
			}
			f.Rules = slices.Delete(slices.Clone(f.Rules), n, n+1)
		case "remove":
			cf.Times = slices.DeleteFunc(cf.Times, func(t home.Time) bool { return t.Folder == id })
			cf.Folders = slices.Delete(slices.Clone(cf.Folders), i, i+1)
		default:
			return fs.ErrNotExist
		}
		return nil
	})
	if err != nil {
		return err
	}
	if do == "remove" {
		return s.go_(c, "/", "The folder is no longer in the list. Nothing in it was changed.")
	}
	return s.go_(c, "/folder/"+id, "Saved.")
}

// saved finds a job a form can begin with: a kind, an own recipe, one of the team, or a proposal of a model.
func (s *Server) saved(from, kind string) (j job.Job, where string, err error) {
	what, id, _ := strings.Cut(from, ":")
	switch what {
	case "own":
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, r := range s.conf.Recipes {
			if r.ID == id {
				return r.Job, "own", nil
			}
		}
		return j, "", fs.ErrNotExist
	case "team":
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.team != nil {
			for _, r := range s.team.Now.Recipes {
				if fmt.Sprint(r.ID) == id {
					return r.Job, "team", nil
				}
			}
		}
		return j, "", fs.ErrNotExist
	case "ask":
		q, err := s.question(id)
		if err != nil || q.Job == nil {
			return j, "", fs.ErrNotExist
		}
		return *q.Job, "model", nil
	case "plan":
		v, err := s.plan(id)
		if err != nil {
			return j, "", err
		}
		return v.Plan.Job, "plan", nil
	}
	j, ok := job.Blank(kind)
	if !ok {
		return j, "", fs.ErrNotExist
	}
	return j, "", nil
}

func (s *Server) jobForm(c rq) error {
	f, _, err := s.folder(c.f("folder"))
	if err != nil {
		return err
	}
	j, where, err := s.saved(c.f("from"), c.f("kind"))
	if err != nil {
		return err
	}
	return s.render(c, "job", row{"Title": j.Title, "F": f, "J": j, "From": c.f("from"), "Where": where, "Say": j.Say(), "Edit": where != "own" && where != "team" || c.f("edit") != "", "May": s.mayAlone()})
}

func (s *Server) mayAlone() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.alone() }

// alone reports whether jobs may run without a yes. The caller holds the lock.
func (s *Server) alone() bool { return s.team == nil || s.team.Now.Alone }

func (s *Server) jobStart(c rq) error {
	f, _, err := s.folder(c.f("folder"))
	if err != nil {
		return err
	}
	var j job.Job
	if c.f("kind") != "" {
		j = job.FromForm(c.R.PostForm)
	} else if j, _, err = s.saved(c.f("from"), ""); err != nil {
		return err
	}
	an := map[string]string{}
	for _, q := range j.Questions {
		an[q.Key] = c.f("a:" + q.Key)
	}
	// the form comes back with everything that was typed, and says what is wrong
	wrong := func(err error) error {
		return s.render(c, "job", row{"Title": j.Title, "F": f, "J": j, "From": c.f("from"), "Edit": c.f("kind") != "", "May": s.mayAlone(), "Wrong": sentence(err), "Answers": an, "Say": j.Say()})
	}
	if err := j.Check(); err != nil {
		return wrong(err)
	}
	switch c.f("do") {
	case "keep": // as an own recipe
		id := secret()[:10]
		if err := s.change(func(cf *home.Config) error {
			if len(cf.Recipes) >= 300 {
				return oops("There is room for 300 recipes.")
			}
			what, old, _ := strings.Cut(c.f("from"), ":")
			for i := range cf.Recipes {
				if what == "own" && cf.Recipes[i].ID == old {
					cf.Recipes[i].Job, id = j, old
					return nil
				}
			}
			cf.Recipes = append(cf.Recipes, home.Recipe{ID: id, Job: j})
			return nil
		}); err != nil {
			return err
		}
		return s.go_(c, "/job?folder="+f.ID+"&from=own:"+id, "Kept as a recipe.")
	case "time":
		if _, err := j.With(an); err != nil {
			return wrong(err)
		}
		h, _ := strconv.Atoi(c.f("hours"))
		if h < 1 || h > 24*31 {
			return oops("Choose how often it should happen.")
		}
		if err := s.change(func(cf *home.Config) error {
			cf.Times = append(cf.Times, home.Time{ID: secret()[:10], Folder: f.ID, Job: j, Answers: an, Hours: h, Alone: c.f("alone") == "1" && s.alone(), Next: s.now()})
			return nil
		}); err != nil {
			return err
		}
		return s.go_(c, "/times", "Set. It happens while this program is open.")
	}
	k, err := j.With(an)
	if err != nil {
		return wrong(err)
	}
	t := s.run("Making a plan: "+k.Title, func(ctx context.Context, t *task) (string, error) {
		v, err := s.make(ctx, f, k, "", t.tell)
		if err != nil {
			return "", err
		}
		return "/plan/" + v.ID, nil
	})
	return s.go_(c, "/task/"+t.ID, "")
}

// make works out a plan. It does not change anything in the folder.
func (s *Server) make(ctx context.Context, f home.Folder, j job.Job, by string, tell func(string, int, int)) (*work.Saved, error) {
	if _, err := tree.Place(f.Dir, s.home.Dir); err != nil {
		return nil, err
	}
	_, rules := s.at(f.Dir)
	t, err := tree.Open(f.Dir, rules)
	if err != nil {
		return nil, err
	}
	defer func() { _ = t.Close() }()
	d, err := s.store.Draft()
	if err != nil {
		return nil, err
	}
	p, err := (&job.Maker{Tree: t, Style: style(f), Now: s.now(), Keep: d.Keep, Progress: tell}).Plan(ctx, j)
	if err != nil {
		d.Drop()
		return nil, err
	}
	v, err := s.store.Save(d, f.Dir, by, p)
	if err != nil {
		d.Drop()
		return nil, err
	}
	s.mu.Lock()
	s.hold(v)
	s.mu.Unlock()
	return v, nil
}

// hold keeps a few plans in memory. The caller holds the lock.
func (s *Server) hold(v *work.Saved) {
	if len(s.plans) > 6 {
		for k, o := range s.plans {
			o.Close()
			delete(s.plans, k)
			break
		}
	}
	s.plans[v.ID] = v
}

func (s *Server) plan(id string) (*work.Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.plans[id]; v != nil {
		return v, nil
	}
	v, err := s.store.Plan(id)
	if err == nil {
		s.hold(v)
	}
	return v, err
}

func (s *Server) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.plans[id]; v != nil {
		v.Close()
		delete(s.plans, id)
	}
	_ = s.store.Discard(id)
}

const perPage = 100

func cut[T any](xs []T, page int) (out []T, at, pages int) {
	pages = max(1, (len(xs)+perPage-1)/perPage)
	at = min(max(page, 1), pages)
	return xs[(at-1)*perPage : min(at*perPage, len(xs))], at, pages
}

// line is a row of a difference between two texts.
type line struct {
	Op             string
	A, B           int
	Pre, Mid, Post string
}

func lines(a, b string) (out []line) {
	for i, p := range diff.Diff(a, b, 3) {
		if i > 0 {
			out = append(out, line{Op: "~"})
		}
		for _, l := range p.Lines {
			x := line{Op: string(rune(l.Op)), A: l.A, B: l.B, Pre: l.Text}
			if l.From < l.To && l.To <= len(l.Text) {
				x.Pre, x.Mid, x.Post = l.Text[:l.From], l.Text[l.From:l.To], l.Text[l.To:]
			}
			if out = append(out, x); len(out) > 5000 {
				return out
			}
		}
	}
	return
}

func (s *Server) showPlan(c rq) error {
	v, err := s.plan(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	f, _ := s.at(v.Folder)
	s.mu.Lock()
	defer func() { // the page is written under the lock, because decisions may come in at the same time
		s.mu.Unlock()
	}()
	p := v.Plan
	page, _ := strconv.Atoi(c.f("page"))
	show, q := c.f("show"), names.Key(c.f("q"))
	d := row{"Title": v.Title, "V": v, "P": p, "F": f, "Show": show, "Q": c.f("q"), "Say": p.Job.Say()}
	rest, sure := 0, 0
	for _, l := range p.Left {
		if l.Rest {
			rest++
		}
	}
	for _, x := range p.Changes {
		if x.Doubt == "" {
			sure++
		}
	}
	d["Rest"], d["Sure"], d["Unsure"] = rest, sure, len(p.Changes)-sure
	switch {
	case show == "left":
		ls := slices.DeleteFunc(slices.Clone(p.Left), func(l tree.Left) bool { return q != "" && !strings.Contains(names.Key(l.Path), q) })
		slices.SortStableFunc(ls, func(a, b tree.Left) int {
			if a.Rest == b.Rest {
				return 0
			} else if a.Rest {
				return -1
			}
			return 1
		})
		d["Left"], d["At"], d["Pages"] = cut(ls, page)
	case show == "table" && p.Table != nil:
		type tl struct {
			N int
			job.Line
		}
		ls := []tl{}
		for i, l := range p.Table.Lines {
			if q == "" || strings.Contains(names.Key(l.File), q) || q == "?" && slices.ContainsFunc(l.Cells, func(x job.Cell) bool { return x.Doubt != "" }) {
				ls = append(ls, tl{i + 1, l})
			}
		}
		d["Lines"], d["At"], d["Pages"] = cut(ls, page)
		if p.Table.Sum {
			d["Sums"], d["Why"] = p.Table.Sums()
		}
	default:
		cs := []job.Change{}
		for _, x := range p.Changes {
			if (show == "" || show == "ask" && x.Doubt != "" || show == "sure" && x.Doubt == "" || show == "off" && !x.On) && (q == "" || strings.Contains(names.Key(x.From+"\n"+x.To), q)) {
				cs = append(cs, x)
			}
		}
		d["Changes"], d["At"], d["Pages"] = cut(cs, page)
		if p.Texts[0] != "" || p.Texts[1] != "" {
			d["Lines"] = lines(p.Texts[0], p.Texts[1])
		}
	}
	if len(p.Diffs) > 1000 {
		d["More"] = len(p.Diffs) - 1000
		d["Diffs"] = p.Diffs[:1000]
	} else {
		d["Diffs"] = p.Diffs
	}
	x := url.Values{"show": {show}, "q": {c.f("q")}}
	d["Link"] = "/plan/" + v.ID + "?" + x.Encode()
	d["Flash"], d["Bad"], d["Team"], d["Active"], d["Models"], d["Page"] = s.flash, s.bad, s.team, s.active, len(s.models()) > 0, "plan"
	s.flash, s.bad = "", false
	var b strings.Builder
	if err := s.tmpl["plan"].ExecuteTemplate(&b, "page", d); err != nil {
		return err
	}
	c.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err = c.Write([]byte(b.String()))
	return err
}

func (s *Server) mark(c rq) error {
	v, err := s.plan(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	n := func(k string) int { x, _ := strconv.Atoi(c.f(k)); return x }
	m := work.Mark{N: n("n"), Row: n("row"), Col: n("col"), Pick: n("pick"), By: "you"}
	if o := c.f("on"); o != "" {
		b := o == "1"
		m.On = &b
	}
	if _, ok := c.R.PostForm["to"]; ok {
		t := c.R.PostFormValue("to")
		m.To = &t
	}
	if _, ok := c.R.PostForm["text"]; ok && m.Pick == 0 {
		t := c.R.PostFormValue("text")
		m.Text = &t
	}
	if a := c.f("all"); a == "sure" || a == "ask" {
		m.All = a
	}
	s.mu.Lock()
	if s.frozen == v.ID {
		s.mu.Unlock()
		return oops("This plan is being carried out at this moment.")
	}
	err = v.Decide(m)
	on, ask := v.On, v.Ask
	s.mu.Unlock()
	if err != nil {
		return oops(err.Error())
	}
	if c.R.Header.Get("Accept") == "application/json" {
		answer(c, 200, row{"on": count(on), "ask": count(ask)})
		return nil
	}
	back := c.f("back")
	if !strings.HasPrefix(back, "/plan/") {
		back = "/plan/" + v.ID
	}
	return s.go_(c, back, "")
}

// ready shows what will really happen now, after everything that was crossed out.
func (s *Server) ready(c rq) error {
	v, err := s.plan(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	if v.Run != "" {
		return s.go_(c, "/run/"+v.Run, "")
	}
	_, rules := s.at(v.Folder)
	t, err := tree.Open(v.Folder, rules)
	if err != nil {
		return oops(err.Error())
	}
	defer func() { _ = t.Close() }()
	s.mu.Lock()
	cs, l, err := v.Final(c.R.Context(), t)
	doubt := 0
	if v.Plan.Table != nil {
		for _, x := range v.Plan.Table.Lines {
			for _, y := range x.Cells {
				if y.Doubt != "" {
					doubt++
				}
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	moved, made, replaced := 0, 0, 0
	other, not, dirs := []job.Change{}, []job.Change{}, map[string]bool{}
	for _, x := range cs {
		if !x.On {
			not = append(not, x)
			continue
		}
		switch x.Do {
		case job.Move:
			moved++
		case job.Make:
			made++
		case job.Replace:
			replaced++
		}
		for i := range x.To {
			if x.To[i] == '/' && !l.IsDir(x.To[:i]) {
				dirs[x.To[:i]] = true
			}
		}
		if x.Was != x.To && x.By == "" {
			other = append(other, x)
		}
	}
	return s.render(c, "ready", row{"Title": "Before it happens", "V": v, "Moved": moved, "Made": made, "Replaced": replaced, "Dirs": len(dirs), "Other": other[:min(200, len(other))], "Not": not[:min(200, len(not))], "Doubt": doubt, "N": moved + made + replaced})
}

func send(c rq, file, name string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	c.Header().Set("Content-Type", "application/octet-stream")
	c.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(names.Clean(filepath.Base(name))))
	http.ServeContent(c, c.R, "", time.Time{}, f)
	return nil
}

// newFile shows the text of a file that does not exist yet.
func (s *Server) newFile(c rq) error {
	v, err := s.plan(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	n, _ := strconv.Atoi(c.R.PathValue("n"))
	s.mu.Lock()
	if n < 1 || n > len(v.Plan.Changes) || v.Plan.Changes[n-1].Do == job.Move {
		s.mu.Unlock()
		return fs.ErrNotExist
	}
	x := v.Plan.Changes[n-1]
	s.mu.Unlock()
	if x.Body == job.Rendered {
		return s.go_(c, "/plan/"+v.ID+"?show=table", "")
	}
	p, err := v.Body(x.Body)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	d, err := doc.Read(x.To, b)
	if err != nil {
		return oops(err.Error())
	}
	return s.render(c, "text", row{"Title": filepath.Base(x.To), "V": v, "X": x, "Text": d.Text(200000)})
}

// begin takes the only place for a run.
func (s *Server) begin(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != "" {
		return oops("Another run is going on. Wait until it has ended.")
	}
	s.active = id
	return nil
}

func (s *Server) end() { s.mu.Lock(); s.active = ""; s.mu.Unlock() }

func (s *Server) carry(ctx context.Context, v *work.Saved, by string, tell func(string, int, int)) (*work.Work, error) {
	if err := s.begin("new"); err != nil {
		return nil, err
	}
	defer s.end()
	_, rules := s.at(v.Folder)
	s.mu.Lock()
	s.frozen = v.ID // from here on nobody can change a decision
	x := *v
	s.mu.Unlock()
	w, err := s.store.Start(ctx, &x, rules, by)
	s.mu.Lock()
	s.frozen = ""
	if err == nil {
		s.active, v.Run = w.ID, w.ID
		v.Close()
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	defer w.Close()
	w.Tell = func(done, all int) { tell("Working", done, all) }
	_ = w.Do(ctx) // the page of the run says why it stopped
	return w, nil
}

func (s *Server) runPlan(c rq) error {
	v, err := s.plan(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	if v.Run != "" {
		return s.go_(c, "/run/"+v.Run, "")
	}
	if s.running() != "" {
		return oops("Another run is going on. Wait until it has ended.")
	}
	t := s.run("Working on "+v.Title, func(ctx context.Context, t *task) (string, error) {
		w, err := s.carry(ctx, v, "", t.tell)
		if err != nil {
			return "", err
		}
		return "/run/" + w.ID, nil
	})
	return s.go_(c, "/task/"+t.ID, "")
}

type outcome struct {
	N     int
	Do    string
	From  string
	To    string
	R     work.Result
	Old   bool
	Short bool
}

func (s *Server) outcomes(w *work.Work, bad bool) (out []outcome) {
	for i, st := range w.Steps {
		r := w.Results[i]
		if st.Home != "" && st.Home == st.From && r.S != "fail" || r.S == "same" {
			continue // the first half of a swap
		}
		if bad && r.S != "fail" && r.U != "left" && r.S != "" {
			continue
		}
		x := outcome{N: i, Do: st.Do, From: st.From, To: st.To, R: r}
		if st.Home != "" {
			x.From = st.Home
		}
		if st.Do == "replace" && r.S == "done" {
			_, _, x.Old = w.Old(i)
		}
		out = append(out, x)
	}
	return
}

func (s *Server) showRun(c rq) error {
	w, err := s.store.Look(c.R.PathValue("id"))
	if err != nil {
		return err
	}
	page, _ := strconv.Atoi(c.f("page"))
	bad := c.f("show") == "bad"
	out, at, pages := cut(s.outcomes(w, bad), page)
	left := 0
	for _, r := range w.Results {
		if r.U == "left" {
			left++
		}
	}
	return s.render(c, "run", row{"Title": w.Title, "W": w, "Out": out, "At": at, "Pages": pages, "Bad1": bad, "LeftN": left, "Going": s.running() == w.ID, "Link": "/run/" + w.ID + "?show=" + url.QueryEscape(c.f("show"))})
}

func (s *Server) runDo(c rq) error {
	id := c.R.PathValue("id")
	w, err := s.store.Look(id)
	if err != nil {
		return err
	}
	do := c.R.PathValue("do")
	switch do {
	case "back", "on":
		if s.running() != "" {
			return oops("Another run is going on. Wait until it has ended.")
		}
		title := "Going on with " + w.Title
		if do == "back" {
			title = "Taking back " + w.Title
		}
		t := s.run(title, func(ctx context.Context, t *task) (string, error) {
			if err := s.begin(id); err != nil {
				return "", err
			}
			defer s.end()
			_, rules := s.at(w.Folder)
			w, err := s.store.Open(id, rules)
			if err != nil {
				return "", err
			}
			defer w.Close()
			w.Tell = func(done, all int) { t.tell("Working", done, all) }
			if do == "back" {
				_ = w.TakeBack(ctx)
			} else {
				_ = w.Do(ctx)
			}
			return "/run/" + id, nil
		})
		return s.go_(c, "/task/"+t.ID, "")
	case "forget":
		if err := s.store.Forget(id); err != nil {
			return oops(err.Error())
		}
		return s.go_(c, "/run/"+id, "The records and the kept files of this run were removed. It cannot be taken back any more.")
	case "share":
		return s.share(c, w)
	}
	return fs.ErrNotExist
}

// report prepares what the team would see. Names of files are only in it when the person wants that.
func (s *Server) report(w *work.Work, withNames bool, text string) link.Report {
	r := link.Report{Title: w.Title, Kind: w.Kind, At: w.Began.Unix(), Good: w.Good, Bad: w.Bad, Text: plain.Cut(plain.Text(text), 2000), Lines: []string{}}
	if !withNames {
		return r
	}
	_, rules := s.at(w.Folder)
	t := tree.Tree{Rules: rules}
	for _, o := range s.outcomes(w, false) {
		if o.Do == "mkdir" || o.Do == "rmdir" {
			continue
		}
		if len(r.Lines) == 300 {
			r.Lines = append(r.Lines, "and more")
			break
		}
		if _, _, private := t.Says(o.From); private {
			continue
		}
		if _, _, private := t.Says(o.To); private {
			continue
		}
		l := tree.Show(o.To)
		if o.From != "" {
			l = tree.Show(o.From) + " → " + l
		} else {
			l = map[string]string{"make": "new: ", "replace": "replaced: "}[o.Do] + l
		}
		if o.R.S == "fail" {
			l += " (not done: " + o.R.Why + ")"
		}
		r.Lines = append(r.Lines, l)
	}
	return r
}

func (s *Server) share(c rq, w *work.Work) error {
	s.mu.Lock()
	t := s.team
	s.mu.Unlock()
	if t == nil {
		return oops("This computer is not connected to a team.")
	}
	r := s.report(w, c.f("names") == "1", c.f("text"))
	if c.f("sure") != "1" {
		return s.render(c, "share", row{"Title": "Share a report", "W": w, "R": r, "Names": c.f("names") == "1"})
	}
	u, err := t.Share(c.R.Context(), r)
	if err != nil {
		return err
	}
	return s.go_(c, "/run/"+w.ID, "The report is on the server of your team: "+u)
}

func (s *Server) recipe(c rq) error {
	id := c.R.PathValue("id")
	s.mu.Lock()
	i := slices.IndexFunc(s.conf.Recipes, func(r home.Recipe) bool { return r.ID == id })
	t := s.team
	var r home.Recipe
	if i >= 0 {
		r = s.conf.Recipes[i]
	}
	s.mu.Unlock()
	switch {
	case id == "import":
		j, err := job.Read([]byte(c.f("text")))
		if err != nil {
			return oops(err.Error())
		}
		if err := s.change(func(cf *home.Config) error {
			cf.Recipes = append(cf.Recipes, home.Recipe{ID: secret()[:10], Job: j})
			return nil
		}); err != nil {
			return err
		}
		return s.go_(c, "/recipes", "Taken over. Read what it does before you use it.")
	case i < 0:
		return fs.ErrNotExist
	case c.f("do") == "delete":
		if err := s.change(func(cf *home.Config) error {
			cf.Recipes = slices.DeleteFunc(slices.Clone(cf.Recipes), func(x home.Recipe) bool { return x.ID == id })
			return nil
		}); err != nil {
			return err
		}
		return s.go_(c, "/recipes", "Deleted.")
	case c.f("do") == "propose":
		if t == nil {
			return oops("This computer is not connected to a team.")
		}
		u, err := t.Propose(c.R.Context(), r.Job)
		if err != nil {
			return err
		}
		return s.go_(c, "/recipes", "It is a draft on the server now. Submit it there, and a manager can approve it: "+u)
	case c.f("do") == "export":
		b, err := json.MarshalIndent(r.Job, "", "  ")
		if err != nil {
			return err
		}
		c.Header().Set("Content-Type", "application/json")
		c.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(names.Clean(r.Job.Title)+".json"))
		_, err = c.Write(b)
		return err
	}
	return fs.ErrNotExist
}

func (s *Server) setTeam(c rq) error {
	s.mu.Lock()
	t := s.team
	s.mu.Unlock()
	switch c.R.PathValue("do") {
	case "connect":
		if t != nil && !t.Old {
			return oops("Remove the present connection first.")
		}
		p, err := link.Begin(c.R.Context(), c.f("url"), c.f("name"))
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.pair = p
		s.mu.Unlock()
		go func() {
			n, err := p.Wait(s.bg, s.home)
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.pair != p {
				return
			}
			if s.pair = nil; err != nil {
				s.flash, s.bad = sentence(err), true
				return
			}
			ctx, cancel := context.WithTimeout(s.bg, 30*time.Second)
			defer cancel()
			_ = n.Refresh(ctx)
			s.team, s.flash, s.bad = n, "Connected. The rules and recipes of your team are here.", false
		}()
		return s.go_(c, "/team", "")
	case "refresh":
		s.refresh()
		return s.go_(c, "/team", "")
	case "leave":
		if t == nil {
			return fs.ErrNotExist
		}
		err := t.Leave(c.R.Context())
		s.mu.Lock()
		s.team, s.pair = nil, nil
		s.mu.Unlock()
		if err != nil {
			return s.go_(c, "/team", "The connection was removed here. The server could not be reached, so a manager should disconnect this computer there as well.")
		}
		return s.go_(c, "/team", "Disconnected on both sides.")
	}
	return fs.ErrNotExist
}

func (s *Server) setModel(c rq) error {
	name := c.f("name")
	if c.f("do") == "delete" {
		if err := s.change(func(cf *home.Config) error {
			cf.Models = slices.DeleteFunc(slices.Clone(cf.Models), func(m home.Model) bool { return m.Name == name })
			return nil
		}); err != nil {
			return err
		}
		return s.go_(c, "/models", "Removed.")
	}
	num := func(k string) float64 { x, _ := strconv.ParseFloat(c.f(k), 64); return max(0, min(x, 1e5)) }
	m := home.Model{Name: name, URL: strings.TrimRight(c.f("url"), "/"), Model: c.f("model"), Key: c.f("key"), Window: int(num("window")), In: num("in"), Out: num("out")}
	if m.Name == "" || m.Model == "" || plain.Line(m.Name) != m.Name || len(m.Name) > 60 {
		return oops("Give the model a short name and write what the service calls it.")
	}
	if err := direct(m).Check(); err != nil {
		return oops(err.Error())
	}
	if err := s.change(func(cf *home.Config) error {
		if slices.ContainsFunc(cf.Models, func(x home.Model) bool { return x.Name == m.Name }) {
			return oops("There is a model with this name already.")
		}
		cf.Models = append(cf.Models, m)
		return nil
	}); err != nil {
		return err
	}
	return s.go_(c, "/models", "Saved. The key is in a file only you can read.")
}

func (s *Server) setTime(c rq) error {
	id := c.R.PathValue("id")
	err := s.change(func(cf *home.Config) error {
		i := slices.IndexFunc(cf.Times, func(t home.Time) bool { return t.ID == id })
		if i < 0 {
			return fs.ErrNotExist
		}
		switch c.f("do") {
		case "off":
			cf.Times[i].Off = true
		case "on":
			cf.Times[i].Off = false
		case "now":
			cf.Times[i].Next = s.now()
		case "delete":
			cf.Times = slices.Delete(slices.Clone(cf.Times), i, i+1)
		default:
			return fs.ErrNotExist
		}
		return nil
	})
	if err != nil {
		return err
	}
	if c.f("do") == "now" {
		go s.clock()
	}
	return s.go_(c, "/times", "")
}

// clock does the jobs whose time has come.
func (s *Server) clock() {
	s.mu.Lock()
	var t home.Time
	for i := range s.conf.Times {
		if x := &s.conf.Times[i]; !x.Off && !s.now().Before(x.Next) {
			x.Next = s.now().Add(time.Duration(x.Hours) * time.Hour)
			t = *x
			break
		}
	}
	if t.ID == "" {
		s.mu.Unlock()
		return
	}
	_ = s.save()
	alone := t.Alone && s.alone()
	s.mu.Unlock()
	say, plan := s.once(t, alone)
	_ = s.change(func(cf *home.Config) error {
		for i := range cf.Times {
			if x := &cf.Times[i]; x.ID == t.ID {
				x.Say, x.Plan = when(s.now())+": "+say, plan
			}
		}
		return nil
	})
}

func (s *Server) once(t home.Time, alone bool) (say, plan string) {
	f, _, err := s.folder(t.Folder)
	if err != nil {
		return "the folder is not in the list any more", ""
	}
	j, err := t.Job.With(t.Answers)
	if err != nil {
		return sentence(err), ""
	}
	if old, err := s.plan(t.Plan); err == nil && old.Run == "" { // the plan from last time that nobody carried out
		s.drop(t.Plan)
	}
	v, err := s.make(s.bg, f, j, "time", func(string, int, int) {})
	if err != nil {
		return sentence(err), ""
	}
	if len(v.Plan.Changes) == 0 && len(v.Plan.Diffs) == 0 {
		s.drop(v.ID)
		return "there was nothing to do", ""
	}
	if !alone || v.On == 0 {
		return fmt.Sprintf("a plan with %d changes waits for you", len(v.Plan.Changes)), v.ID
	}
	w, err := s.carry(s.bg, v, "time", func(string, int, int) {})
	if err != nil {
		return sentence(err), v.ID
	}
	say = fmt.Sprintf("%d changes were made", w.Good)
	if w.Bad > 0 {
		say += fmt.Sprintf(", %d did not work", w.Bad)
	}
	if v.Ask > 0 {
		say += fmt.Sprintf("; %d unsure ones were left as they are", v.Ask)
	}
	return say, v.ID
}
