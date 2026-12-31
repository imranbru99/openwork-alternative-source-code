package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/link"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
)

const reportQuery = "SELECT t.*, u.name AS person, (SELECT COUNT(*) FROM remarks m WHERE m.report_id=t.id) AS remarks FROM reports t JOIN users u ON u.id=t.user_id WHERE t.workspace_id=?"

func reportLines(r Row) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(r.S("lines")), &out)
	return out
}

func (s *service) reportRoutes() {
	a := s.a
	s.device("POST /api/v1/device/report", "viewer", func(c *ctx, d device) error {
		var in link.Report
		if err := read(c, 1<<20, &in); err != nil {
			return err
		}
		t := plain.Cut(plain.Line(in.Title), 120)
		if _, ok := job.Titles[in.Kind]; t == "" || !ok || in.Good < 0 || in.Bad < 0 || in.Good+in.Bad > 10_000_000 || len(in.Lines) > 301 {
			return userErr("The report cannot be read.")
		}
		at := in.At
		if n := s.now().Unix(); at <= 0 || at > n {
			at = n
		}
		ls := []string{}
		for _, l := range in.Lines {
			ls = append(ls, plain.Cut(plain.Line(l), 2000))
		}
		b, err := json.Marshal(ls)
		if err != nil {
			return err
		}
		if !a.Allow("report:"+c.WS.S("id"), 200, 24*3600*1e9) {
			return userErr("Your team has shared 200 reports today. Try again tomorrow.")
		}
		id, err := a.DB.Insert("reports", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "device": d.name, "title": t, "kind": in.Kind, "done_at": at, "good": in.Good, "bad": in.Bad, "text": plain.Cut(strings.TrimSpace(plain.Text(in.Text)), 2000), "lines": string(b), "created_at": platform.Now()})
		if err != nil {
			return err
		}
		c.Audit("report.share", t)
		return c.JSON(201, Row{"id": id, "url": fmt.Sprintf("%s/app/reports/%d", a.Cfg.BaseURL, id)})
	})
	s.device("POST /api/v1/device/recipe", "editor", func(c *ctx, _ device) error {
		var in json.RawMessage
		if err := read(c, 100<<10, &in); err != nil {
			return err
		}
		id, n, err := s.propose(c, in)
		if err != nil {
			return err
		}
		return c.JSON(201, Row{"id": id, "version": n, "url": fmt.Sprintf("%s/app/recipes/%d?v=%d", a.Cfg.BaseURL, id, n)})
	})
	a.Member("GET /app/reports", "viewer", func(c *ctx) error {
		page := max(1, Row{"n": c.F("page")}.I("n"))
		const per = 50
		rs, err := a.DB.All(reportQuery+" ORDER BY t.id DESC LIMIT ? OFFSET ?", c.WSID(), per+1, (page-1)*per)
		if err != nil {
			return err
		}
		d := Row{"Title": "Reports", "At": page}
		if len(rs) > per {
			rs, d["Next"] = rs[:per], page+1
		}
		d["Rows"], d["Prev"] = rs, page-1
		return c.Render("reports", d)
	})
	a.Member("GET /app/reports/{id}", "viewer", func(c *ctx) error {
		r, err := a.DB.One(reportQuery+" AND t.id=?", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if r == nil {
			return platform.ErrNotFound
		}
		ms, err := a.DB.All("SELECT m.*, u.name AS person FROM remarks m JOIN users u ON u.id=m.user_id WHERE m.report_id=? ORDER BY m.id", r.I("id"))
		if err != nil {
			return err
		}
		type pair struct{ From, To, Note string }
		ps := []pair{}
		for _, l := range reportLines(r) {
			p := pair{To: l}
			if a, b, ok := strings.Cut(l, " → "); ok {
				p = pair{From: a, To: b}
			} else if k, b, ok := strings.Cut(l, ": "); ok && (k == "new" || k == "replaced") {
				p = pair{From: map[string]string{"new": "new file", "replaced": "replaced, the old one is kept"}[k], To: b}
			}
			if b, n, ok := strings.Cut(p.To, " (not done: "); ok {
				p.To, p.Note = b, "not done: "+strings.TrimSuffix(n, ")")
			}
			ps = append(ps, p)
		}
		return c.Render("report", Row{"Title": r.S("title"), "R": r, "Lines": ps, "Remarks": ms, "Kind": job.Titles[r.S("kind")], "Mine": r.I("user_id") == c.UID() || c.Can("manager")})
	})
	a.Member("POST /app/reports/{id}/remark", "editor", func(c *ctx) error {
		r, err := a.Record("reports", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		t := strings.TrimSpace(plain.Text(c.F("text")))
		if t == "" || len([]rune(t)) > 2000 {
			return userErr("Write a remark with at most 2,000 characters.")
		}
		if _, err := a.DB.Insert("remarks", Row{"report_id": r.I("id"), "user_id": c.UID(), "text": t, "created_at": platform.Now()}); err != nil {
			return err
		}
		here := "/app/reports/" + r.S("id")
		if u := r.I("user_id"); u != c.UID() && a.DB.Int("SELECT COUNT(*) FROM members WHERE workspace_id=? AND user_id=?", c.WSID(), u) > 0 {
			a.Notify(u, fmt.Sprintf("%s wrote about “%s”", c.User.S("name"), r.S("title")), here)
		}
		return c.Go(here, "")
	})
	a.Member("POST /app/reports/{id}/delete", "viewer", func(c *ctx) error {
		r, err := a.Record("reports", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if r.I("user_id") != c.UID() && !c.Can("manager") {
			return platform.ErrForbidden
		}
		if _, err := a.DB.Run("DELETE FROM reports WHERE id=?", r.I("id")); err != nil {
			return err
		}
		c.Audit("report.delete", r.S("title"))
		return c.Go("/app/reports", "The report is deleted.")
	})
	a.API("GET /api/v1/reports", "viewer", func(c *ctx) error {
		page := max(1, Row{"n": c.F("page")}.I("n"))
		rs, err := a.DB.All(reportQuery+" ORDER BY t.id DESC LIMIT 100 OFFSET ?", c.WSID(), (page-1)*100)
		if err != nil {
			return err
		}
		out := []Row{}
		for _, r := range rs {
			out = append(out, Row{"id": r.I("id"), "title": r.S("title"), "kind": r.S("kind"), "person": r.S("person"), "done_at": r.I("done_at"), "changed": r.I("good"), "not_done": r.I("bad"), "text": r.S("text"), "lines": reportLines(r)})
		}
		return c.JSON(200, Row{"reports": out})
	})
}
