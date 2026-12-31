package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/imranbru99/openwork-alternative-source-code/internal/diff"
	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
)

// write adds a version. Nothing changes on any computer until somebody has approved it.
func (s *service) write(c *ctx, id int64, j job.Job) (rid, n int64, err error) {
	if id > 0 {
		if _, err := s.a.Record("recipes", c.WSID(), id); err != nil {
			return 0, 0, err
		}
	}
	if err := j.Check(); err != nil {
		return 0, 0, userErr(sentence(err))
	}
	b, err := json.Marshal(j)
	if err != nil {
		return 0, 0, err
	}
	err = s.in(func(tx store) error {
		others, err := tx.All("SELECT id,name FROM recipes WHERE workspace_id=? AND id<>?", c.WSID(), id)
		if err != nil {
			return err
		}
		for _, o := range others {
			if names.Key(o.S("name")) == names.Key(j.Title) {
				return userErr("There is a recipe with this name already. Open it and write a new version.")
			}
		}
		if id == 0 {
			if len(others) >= 200 {
				return userErr("There is room for 200 recipes.")
			}
			if id, err = tx.Insert("recipes", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "name": j.Title, "created_at": platform.Now()}); err != nil {
				return err
			}
		}
		n = tx.Int("SELECT MAX(n) FROM versions WHERE recipe_id=?", id) + 1
		_, err = tx.Insert("versions", Row{"recipe_id": id, "n": n, "user_id": c.UID(), "kind": j.Kind, "about": j.About, "job": string(b), "created_at": platform.Now()})
		return err
	})
	if err == nil {
		c.Audit("recipe.write", fmt.Sprintf("%s, version %d", j.Title, n))
	}
	return id, n, err
}

func sentence(err error) string {
	t := strings.TrimSuffix(plain.Line(err.Error()), ".")
	for i, r := range t {
		return strings.ToUpper(string(r)) + t[i+utf8.RuneLen(r):] + "."
	}
	return t
}

// steps are the sentences of a job, one in each line.
func steps(r Row) string {
	j, err := job.Read([]byte(r.S("job")))
	if err != nil {
		return "This version cannot be read any more.\n"
	}
	return strings.Join(j.Say(), "\n") + "\n"
}

// propose adds a version to the recipe with this name, or a new recipe.
func (s *service) propose(c *ctx, b []byte) (id, n int64, err error) {
	j, err := job.Read(b)
	if err != nil {
		return 0, 0, userErr(sentence(err))
	}
	rs, err := s.a.DB.All("SELECT r.id,r.name,(SELECT kind FROM versions v WHERE v.recipe_id=r.id LIMIT 1) AS kind FROM recipes r WHERE r.workspace_id=?", c.WSID())
	if err != nil {
		return 0, 0, err
	}
	for _, r := range rs {
		if names.Key(r.S("name")) == names.Key(j.Title) {
			if r.S("kind") != j.Kind {
				return 0, 0, userErr("There is a recipe with this name already, and it is of another kind. Choose another name.")
			}
			id = r.I("id")
		}
	}
	return s.write(c, id, j)
}

// live puts a version to use. The recipe is called as this version is.
func live(tx store, id, n int64) error {
	v, err := tx.One("SELECT r.workspace_id,v.job FROM versions v JOIN recipes r ON r.id=v.recipe_id WHERE v.recipe_id=? AND v.n=?", id, n)
	if err != nil || v == nil {
		return err
	}
	j, err := job.Read([]byte(v.S("job")))
	if err != nil {
		return userErr("This version cannot be read any more. Write a new one.")
	}
	others, err := tx.All("SELECT name FROM recipes WHERE workspace_id=? AND id<>?", v.I("workspace_id"), id)
	if err != nil {
		return err
	}
	for _, o := range others {
		if names.Key(o.S("name")) == names.Key(j.Title) {
			return userErr("Another recipe has this name by now. Write a new version with another name.")
		}
	}
	return tx.Run("UPDATE recipes SET live=?, name=? WHERE id=?", n, j.Title, id)
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func kinds() (out [][2]string) {
	for _, k := range job.Kinds {
		out = append(out, [2]string{k, job.Titles[k]})
	}
	return
}

type line struct {
	Op, Text string
}

func compare(a, b string) (out []line) {
	for _, p := range diff.Diff(a, b, 1000) {
		for _, l := range p.Lines {
			out = append(out, line{string(rune(l.Op)), l.Text})
		}
	}
	return
}

// deciders are the people who can approve a version somebody else wrote.
func (s *service) deciders(ws, author int64) []Row {
	rs, _ := s.a.DB.All("SELECT m.user_id FROM members m JOIN users u ON u.id=m.user_id AND u.status='active' WHERE m.workspace_id=? AND m.role IN ('manager','owner') AND m.user_id<>?", ws, author)
	return rs
}

// mayDecide lets nobody approve their own text, unless there is nobody else who could.
func (s *service) mayDecide(c *ctx, author int64) bool {
	return c.Can("manager") && (author != c.UID() || len(s.deciders(c.WSID(), author)) == 0)
}

func (s *service) recipeRoutes() {
	a := s.a
	list := func(c *ctx) ([]Row, error) {
		return a.DB.All(`SELECT r.*, u.name AS person, v.about, v.kind, v.n, v.status, l.about AS live_about, l.kind AS live_kind FROM recipes r JOIN users u ON u.id=r.user_id
 JOIN versions v ON v.recipe_id=r.id AND v.n=(SELECT MAX(n) FROM versions WHERE recipe_id=r.id) LEFT JOIN versions l ON l.recipe_id=r.id AND l.n=r.live WHERE r.workspace_id=? ORDER BY r.name`, c.WSID())
	}
	a.Member("GET /app/recipes", "viewer", func(c *ctx) error {
		rs, err := list(c)
		if err != nil {
			return err
		}
		return c.Render("recipes", Row{"Title": "Recipes", "Rows": rs, "Kinds": kinds()})
	})
	a.Member("GET /app/recipes/write", "editor", func(c *ctx) error {
		j, ok := job.Blank(c.F("kind"))
		if !ok {
			return c.Render("recipe_form", Row{"Title": "Write a recipe", "Kinds": kinds()})
		}
		return c.Render("recipe_form", Row{"Title": j.Title, "J": j})
	})
	a.Member("GET /app/recipes/{id}/write", "editor", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		v, err := a.DB.One("SELECT job FROM versions WHERE recipe_id=? ORDER BY n DESC LIMIT 1", r.I("id"))
		if err != nil {
			return err
		}
		j, err := job.Read([]byte(v.S("job")))
		if err != nil {
			return userErr("The newest version cannot be read any more. Write a new recipe.")
		}
		return c.Render("recipe_form", Row{"Title": "New version of " + r.S("name"), "J": j, "R": r})
	})
	save := func(c *ctx) error {
		_ = c.F("kind") // reads the form
		j := job.FromForm(c.R.PostForm)
		r := Row{}
		if id := c.ID("id"); id > 0 {
			var err error
			if r, err = a.Record("recipes", c.WSID(), id); err != nil {
				return err
			}
			if live, _ := a.DB.One("SELECT kind FROM versions WHERE recipe_id=? LIMIT 1", id); live.S("kind") != j.Kind {
				return userErr("A recipe keeps its kind. Write a new one.")
			}
		}
		id, n, err := s.write(c, r.I("id"), j)
		if t, ok := asUser(err); ok { // the form comes back with everything that was typed
			if _, known := job.Blank(j.Kind); !known {
				return err
			}
			c.W.Header().Set("Content-Type", "text/html; charset=utf-8")
			c.W.WriteHeader(422)
			return c.Render("recipe_form", Row{"Title": "Write a recipe", "J": j, "R": r, "Wrong": t})
		}
		if err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/recipes/%d?v=%d", id, n), "Saved as a draft. It reaches the computers after somebody has approved it.")
	}
	a.Member("POST /app/recipes/write", "editor", save)
	a.Member("POST /app/recipes/{id}/write", "editor", save)
	a.Member("GET /app/recipes/{id}", "viewer", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		vs, err := a.DB.All("SELECT v.*, u.name AS person, d.name AS decider FROM versions v JOIN users u ON u.id=v.user_id LEFT JOIN users d ON d.id=v.decided_by WHERE v.recipe_id=? ORDER BY v.n DESC", r.I("id"))
		if err != nil || len(vs) == 0 {
			return err
		}
		at := vs[0]
		for _, v := range vs {
			if v.S("n") == c.F("v") {
				at = v
			}
		}
		data := Row{"Title": r.S("name"), "R": r, "V": at, "Versions": vs, "May": s.mayDecide(c, at.I("user_id")), "Mine": at.I("user_id") == c.UID(), "Say": strings.Split(strings.TrimSpace(steps(at)), "\n"), "Kind": job.Titles[at.S("kind")]}
		if live := r.I("live"); live > 0 && live != at.I("n") {
			for _, v := range vs {
				if v.I("n") == live {
					data["Lines"] = compare(steps(v), steps(at))
				}
			}
		}
		return c.Render("recipe", data)
	})
	a.Member("POST /app/recipes/{id}/v/{n}", "editor", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		id, n := r.I("id"), c.ID("n")
		v, err := a.DB.One("SELECT * FROM versions WHERE recipe_id=? AND n=?", id, n)
		if err != nil {
			return err
		}
		if v == nil {
			return platform.ErrNotFound
		}
		here := fmt.Sprintf("/app/recipes/%d?v=%d", id, n)
		say := []rune(c.F("say"))
		if len(say) > 1000 {
			return userErr("The remark has room for 1,000 characters.")
		}
		from, to, done := "", "", ""
		switch c.F("do") {
		case "submit":
			if v.I("user_id") != c.UID() && !c.Can("manager") {
				return userErr("The person who wrote this version submits it.")
			}
			from, to, done = "draft", "waiting", "Submitted. A manager can approve it now."
		case "approve", "refuse":
			if !c.Can("manager") {
				return platform.ErrForbidden
			}
			if !s.mayDecide(c, v.I("user_id")) {
				return userErr("You wrote this version, so somebody else decides about it.")
			}
			from, to, done = "waiting", "approved", "Approved. The computers of the team get it within ten minutes."
			if c.F("do") == "refuse" {
				if len(say) == 0 {
					return userErr("Write what should be different.")
				}
				to, done = "refused", "Refused. The author sees your remark."
			}
		case "live":
			if !c.Can("manager") {
				return platform.ErrForbidden
			}
			if v.S("status") != "approved" {
				return userErr("Only an approved version can be used.")
			}
			if err := s.in(func(tx store) error { return live(tx, id, n) }); err != nil {
				return err
			}
			c.Audit("recipe.live", fmt.Sprintf("%s, version %d", r.S("name"), n))
			return c.Go(here, fmt.Sprintf("Version %d is in use.", n))
		default:
			return platform.ErrNotFound
		}
		err = s.in(func(tx store) error {
			q, args := "UPDATE versions SET status=?, say=?", []any{to, string(say)}
			if to != "waiting" {
				q, args = q+", decided_by=?, decided_at=?", append(args, c.UID(), platform.Now())
			}
			k, err := tx.Changed(q+" WHERE id=? AND status=?", append(args, v.I("id"), from)...)
			if err != nil {
				return err
			}
			if k == 0 {
				return userErr("Somebody was faster. Look at the page again.")
			}
			if to == "approved" {
				return live(tx, id, n)
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.Audit("recipe."+c.F("do"), fmt.Sprintf("%s, version %d", r.S("name"), n))
		if to == "waiting" {
			for _, d := range s.deciders(c.WSID(), v.I("user_id")) {
				a.Notify(d.I("user_id"), fmt.Sprintf("“%s” version %d waits for a decision", r.S("name"), n), here)
			}
		} else if v.I("user_id") != c.UID() {
			a.Notify(v.I("user_id"), fmt.Sprintf("“%s” version %d was %s", r.S("name"), n, to), here)
		}
		return c.Go(here, done)
	})
	a.Member("POST /app/recipes/{id}/off", "manager", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if _, err := a.DB.Run("UPDATE recipes SET live=0 WHERE id=?", r.I("id")); err != nil {
			return err
		}
		c.Audit("recipe.off", r.S("name"))
		return c.Go(fmt.Sprintf("/app/recipes/%d", r.I("id")), "The computers of the team no longer get it.")
	})
	a.Member("POST /app/recipes/{id}/delete", "manager", func(c *ctx) error {
		r, err := a.Record("recipes", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if _, err := a.DB.Run("DELETE FROM recipes WHERE id=?", r.I("id")); err != nil {
			return err
		}
		c.Audit("recipe.delete", r.S("name"))
		return c.Go("/app/recipes", "Deleted with all versions.")
	})

	a.API("GET /api/v1/recipes", "viewer", func(c *ctx) error {
		rs, err := list(c)
		if err != nil {
			return err
		}
		out := []Row{}
		for _, r := range rs {
			out = append(out, Row{"id": r.I("id"), "kind": first(r.S("live_kind"), r.S("kind")), "name": r.S("name"), "about": r.S("about"), "newest": r.I("n"), "newest_status": r.S("status"), "in_use": r.I("live")})
		}
		return c.JSON(200, Row{"recipes": out})
	})
	a.API("POST /api/v1/recipes", "editor", func(c *ctx) error {
		var in json.RawMessage
		if err := read(c, 100<<10, &in); err != nil {
			return err
		}
		id, n, err := s.propose(c, in)
		if err != nil {
			return err
		}
		return c.JSON(201, Row{"id": id, "version": n, "status": "draft"})
	})
}
