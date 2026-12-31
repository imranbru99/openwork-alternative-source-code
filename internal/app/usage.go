package app

import (
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
)

func micro(n int64) string { return fmt.Sprintf("%d.%06d", n/1_000_000, n%1_000_000) }

// cents reads an amount of dollars. An empty field means no ceiling.
func cents(s string) (int64, error) {
	s = strings.TrimSpace(strings.TrimPrefix(s, "$"))
	if s == "" {
		return -1, nil
	}
	x, err := strconv.ParseFloat(s, 64)
	if err != nil || !(x >= 0 && x <= 1_000_000) {
		return 0, userErr("Write an amount in dollars, for example 25 or 12.50, or leave the field empty for no ceiling.")
	}
	return int64(x*100 + .5), nil
}

func plainCents(n int64) string {
	if n < 0 {
		return ""
	}
	return fmt.Sprintf("%d.%02d", n/100, n%100)
}

const booked = "CASE q.status WHEN 'out' THEN q.reserved ELSE q.cost END"

func (s *service) usageRoutes() {
	a := s.a
	when := func(c *ctx) string {
		if t, err := time.Parse("2006-01", c.F("month")); err == nil {
			return t.Format("2006-01")
		}
		return month(s.now())
	}
	a.Member("GET /app/costs", "viewer", func(c *ctx) error {
		ws, m := c.WSID(), when(c)
		models, err := a.DB.All("SELECT q.model, COUNT(*) AS n, SUM(q.tokens_in) AS i, SUM(q.tokens_out) AS o, SUM("+booked+") AS cost FROM asks q WHERE q.workspace_id=? AND q.month=? AND q.user_id=? GROUP BY q.model ORDER BY cost DESC", ws, m, c.UID())
		if err != nil {
			return err
		}
		last, err := a.DB.All("SELECT q.*, "+booked+" AS booked FROM asks q WHERE q.workspace_id=? AND q.month=? AND q.user_id=? ORDER BY q.id DESC LIMIT 30", ws, m, c.UID())
		if err != nil {
			return err
		}
		for _, rs := range [][]Row{models, last} {
			for _, r := range rs {
				k := "cost"
				if r["booked"] != nil {
					k = "booked"
				}
				r["dollars"] = dollars(r.I(k))
			}
		}
		used, top := spent(a.DB, ws, c.UID(), m), ceiling(a.DB, ws, c.UID())
		d := Row{"Title": "Costs", "Month": m, "Now": month(s.now()), "Models": models, "Last": last, "Used": used, "Top": top, "UsedText": dollars(used), "TopText": dollars(top)}
		months, err := a.DB.All("SELECT DISTINCT month AS m FROM asks WHERE workspace_id=? AND (user_id=? OR ?) ORDER BY 1 DESC LIMIT 24", ws, c.UID(), c.Can("manager"))
		if err != nil {
			return err
		}
		d["Months"] = months
		if c.Can("manager") {
			ps, err := a.DB.All("SELECT u.id, u.name, (m.user_id IS NOT NULL) AS here, k.amount, (SELECT COUNT(*) FROM asks q WHERE q.workspace_id=?1 AND q.month=?2 AND q.user_id=u.id) AS n, (SELECT SUM("+booked+") FROM asks q WHERE q.workspace_id=?1 AND q.month=?2 AND q.user_id=u.id) AS cost FROM users u LEFT JOIN members m ON m.user_id=u.id AND m.workspace_id=?1 LEFT JOIN ceilings k ON k.user_id=u.id AND k.workspace_id=?1 WHERE m.user_id IS NOT NULL OR EXISTS(SELECT 1 FROM asks q WHERE q.workspace_id=?1 AND q.month=?2 AND q.user_id=u.id) ORDER BY cost DESC, u.name", ws, m)
			if err != nil {
				return err
			}
			sum := int64(0)
			for _, p := range ps {
				sum += p.I("cost")
				p["dollars"], p["own"] = dollars(p.I("cost")), ""
				if p["amount"] != nil {
					p["own"] = plainCents(p.I("amount"))
				}
				p["top"] = ceiling(a.DB, ws, p.I("id"))
				p["toptext"] = dollars(p.I("top"))
			}
			pol := s.policy(ws)
			d["People"], d["Sum"], d["Policy"], d["Common"] = ps, dollars(sum), pol, plainCents(pol.Ceiling)
		}
		return c.Render("costs", d)
	})
	a.Member("GET /app/costs/export.csv", "viewer", func(c *ctx) error {
		q, args := "", []any{c.WSID(), when(c)}
		if !c.Can("manager") {
			q, args = " AND q.user_id=?", append(args, c.UID())
		}
		rs, err := a.DB.All("SELECT q.*, u.name AS person, "+booked+" AS booked FROM asks q LEFT JOIN users u ON u.id=q.user_id WHERE q.workspace_id=? AND q.month=?"+q+" ORDER BY q.id", args...)
		if err != nil {
			return err
		}
		c.W.Header().Set("Content-Type", "text/csv; charset=utf-8")
		c.W.Header().Set("Content-Disposition", `attachment; filename="costs-`+when(c)+`.csv"`)
		w := csv.NewWriter(c.W)
		_ = w.Write([]string{"time", "person", "model", "state", "tokens_sent", "tokens_written", "dollars", "estimated"})
		for _, r := range rs {
			_ = w.Write([]string{time.Unix(r.I("created_at"), 0).UTC().Format(time.RFC3339), cell(r.S("person")), cell(r.S("model")), r.S("status"), r.S("tokens_in"), r.S("tokens_out"), micro(r.I("booked")), map[bool]string{true: "yes", false: "no"}[r.B("guessed") || r.S("status") == "out"]})
		}
		w.Flush()
		return w.Error()
	})
	a.Member("POST /app/costs/person/{id}", "manager", func(c *ctx) error {
		if a.DB.Int("SELECT COUNT(*) FROM members WHERE workspace_id=? AND user_id=?", c.WSID(), c.ID("id")) == 0 {
			return platform.ErrNotFound
		}
		n, err := cents(c.F("amount"))
		if err != nil {
			return err
		}
		if n < 0 {
			_, err = a.DB.Run("DELETE FROM ceilings WHERE workspace_id=? AND user_id=?", c.WSID(), c.ID("id"))
		} else {
			_, err = a.DB.Run("INSERT INTO ceilings(workspace_id,user_id,amount) VALUES(?,?,?) ON CONFLICT DO UPDATE SET amount=excluded.amount", c.WSID(), c.ID("id"), n)
		}
		if err != nil {
			return err
		}
		c.Audit("ceiling.person", fmt.Sprintf("person %d: %s", c.ID("id"), plainCents(n)))
		return c.Go("/app/costs", "Saved. It holds from the next question.")
	})
	a.Member("POST /app/costs/policy", "manager", func(c *ctx) error {
		n, err := cents(c.F("ceiling"))
		if err != nil {
			return err
		}
		alone, only := c.F("alone") == "1", c.F("names") == "1"
		if _, err := a.DB.Run("INSERT INTO policies(workspace_id,ceiling,alone,names) VALUES(?,?,?,?) ON CONFLICT DO UPDATE SET ceiling=excluded.ceiling, alone=excluded.alone, names=excluded.names", c.WSID(), n, alone, only); err != nil {
			return err
		}
		c.Audit("policy", fmt.Sprintf("ceiling %s, alone %v, names only %v", plainCents(n), alone, only))
		return c.Go("/app/costs", "Saved. The computers of the team get it within ten minutes.")
	})
	a.API("GET /api/v1/costs", "viewer", func(c *ctx) error {
		m := when(c)
		rs, err := a.DB.All("SELECT q.model, COUNT(*) AS questions, SUM(q.tokens_in) AS tokens_sent, SUM(q.tokens_out) AS tokens_written, SUM("+booked+") AS cost FROM asks q WHERE q.workspace_id=? AND q.month=? GROUP BY q.model ORDER BY q.model", c.WSID(), m)
		if err != nil {
			return err
		}
		sum := int64(0)
		for _, r := range rs {
			sum += r.I("cost")
			r["dollars"] = micro(r.I("cost"))
			delete(r, "cost")
		}
		return c.JSON(200, Row{"month": m, "dollars": micro(sum), "models": rs})
	})
}

// cell keeps a spreadsheet from reading a name as a formula.
func cell(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n\u00a0"); t != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(t)[0]) {
		return "'" + s
	}
	return s
}

// desk is the first page.
func (s *service) desk(c *ctx) (string, Row, error) {
	ws := c.WSID()
	m := month(s.now())
	used, top := spent(s.a.DB, ws, c.UID(), m), ceiling(s.a.DB, ws, c.UID())
	d := Row{"Title": "Overview", "Used": used, "Top": top, "UsedText": dollars(used), "TopText": dollars(top), "Base": s.a.Cfg.BaseURL}
	var err error
	if d["Devices"], err = s.a.DB.All("SELECT * FROM devices WHERE workspace_id=? AND user_id=? AND revoked_at IS NULL ORDER BY seen_at DESC LIMIT 4", ws, c.UID()); err != nil {
		return "", nil, err
	}
	if d["Reports"], err = s.a.DB.All("SELECT t.*, u.name AS person FROM reports t JOIN users u ON u.id=t.user_id WHERE t.workspace_id=? ORDER BY t.id DESC LIMIT 5", ws); err != nil {
		return "", nil, err
	}
	if d["Waiting"], err = s.a.DB.All("SELECT r.id,r.name,v.n,v.about,v.user_id,u.name AS person FROM recipes r JOIN versions v ON v.recipe_id=r.id AND v.status='waiting' JOIN users u ON u.id=v.user_id WHERE r.workspace_id=? ORDER BY v.created_at", ws); err != nil {
		return "", nil, err
	}
	if d["Rules"], err = s.a.DB.All("SELECT * FROM rules WHERE workspace_id=? ORDER BY id DESC LIMIT 6", ws); err != nil {
		return "", nil, err
	}
	if d["Live"], err = s.a.DB.All("SELECT r.*, v.about, v.kind FROM recipes r JOIN versions v ON v.recipe_id=r.id AND v.n=r.live WHERE r.workspace_id=? ORDER BY r.name LIMIT 8", ws); err != nil {
		return "", nil, err
	}
	d["Models"] = s.a.DB.Int("SELECT COUNT(*) FROM models m JOIN connections n ON n.id=m.connection AND n.state='active' WHERE m.workspace_id=? AND m.state='active'", ws)
	return "dashboard", d, nil
}
