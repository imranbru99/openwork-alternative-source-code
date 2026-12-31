package app

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/link"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
)

const pairFor = 600 // seconds

// letters cannot be mistaken for each other.
const letters = "ACDEFGHJKLMNPQRTUVWXY3479"

func newCode() string {
	b := make([]byte, 0, 9)
	for one := make([]byte, 1); len(b) < 9; {
		_, _ = rand.Read(one)
		if len(b) == 4 {
			b = append(b, '-')
		}
		if int(one[0]) < 256/len(letters)*len(letters) {
			b = append(b, letters[int(one[0])%len(letters)])
		}
	}
	return string(b)
}

func cleanCode(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(s))
	if len(s) != 8 {
		return ""
	}
	return s[:4] + "-" + s[4:]
}

func read(c *ctx, most int64, out any) error {
	b, err := io.ReadAll(io.LimitReader(c.R.Body, most+1))
	if err != nil {
		return userErr("The request did not arrive in one piece.")
	}
	if int64(len(b)) > most {
		return userErr("The request is too large.")
	}
	if json.Unmarshal(b, out) != nil {
		return userErr("The request cannot be read.")
	}
	return nil
}

// tell answers a device with an error it can show.
func tell(c *ctx, code int, s string) error { return c.JSON(code, Row{"error": s}) }

// open registers an address for programs that needs no key.
func (s *service) open(pattern string, h platform.Handler) {
	s.a.Public(pattern, func(c *ctx) error {
		err := h(c)
		if err == nil {
			return nil
		}
		if t, ok := asUser(err); ok {
			return tell(c, 422, t)
		}
		if errors.Is(err, platform.ErrNotFound) {
			return tell(c, 404, "This was not found.")
		}
		slog.Error("device request", "path", c.R.URL.Path, "err", err)
		return tell(c, 500, "Something went wrong on the server. The error was logged.")
	})
}

type device struct {
	id   int64
	name string
}

// device registers an address for connected computers. The key belongs to one
// person in one workspace and stops working when the person leaves.
func (s *service) device(pattern, min string, h func(*ctx, device) error) {
	s.open(pattern, func(c *ctx) error {
		key, ok := strings.CutPrefix(c.R.Header.Get("Authorization"), "Bearer os_")
		var d Row
		if ok {
			d, _ = s.a.DB.One("SELECT d.*, m.role FROM devices d JOIN users u ON u.id=d.user_id AND u.status='active' JOIN members m ON m.workspace_id=d.workspace_id AND m.user_id=d.user_id WHERE d.key=? AND d.revoked_at IS NULL", platform.Hash("os_"+key))
		}
		if d == nil {
			return tell(c, 401, "This device is not connected any more.")
		}
		if !s.a.Allow("device:"+d.S("id"), 240, time.Minute) {
			return tell(c, 429, "Too many requests from this device. Wait a minute.")
		}
		c.WS, _ = s.a.DB.One("SELECT * FROM workspaces WHERE id=?", d.I("workspace_id"))
		c.User, _ = s.a.DB.One("SELECT * FROM users WHERE id=?", d.I("user_id"))
		c.Role = d.S("role")
		if c.WS == nil || c.WS.S("status") != "active" {
			return tell(c, 403, "This workspace is suspended.")
		}
		if !c.Can(min) {
			return tell(c, 403, "Your role in the team does not include this. Ask a manager.")
		}
		if platform.Now()-d.I("seen_at") > 30 {
			_, _ = s.a.DB.Run("UPDATE devices SET seen_at=? WHERE id=?", platform.Now(), d.I("id"))
		}
		return h(c, device{d.I("id"), d.S("name")})
	})
}

func (s *service) deviceRoutes() {
	s.open("POST /api/v1/device/begin", func(c *ctx) error {
		if !s.a.Allow("pair:"+c.IP(), 20, 10*time.Minute) {
			return tell(c, 429, "Too many attempts from this address. Wait ten minutes.")
		}
		var in struct{ Name string }
		if err := read(c, 4<<10, &in); err != nil {
			return err
		}
		name := plain.Cut(plain.Line(strings.TrimSpace(in.Name)), 60)
		if name == "" {
			name = "computer"
		}
		ticket, code := platform.Token(24), newCode()
		_, err := s.a.DB.Insert("pairings", Row{"ticket": platform.Hash(ticket), "code": code, "name": name, "ip": c.IP(), "expires_at": platform.Now() + pairFor})
		if err != nil {
			return err
		}
		return c.JSON(200, Row{"code": code, "ticket": ticket, "url": s.a.Cfg.BaseURL + "/app/devices/connect", "every": 2, "for": pairFor})
	})
	s.open("POST /api/v1/device/poll", func(c *ctx) error {
		if !s.a.Allow("poll:"+c.IP(), 600, time.Minute) {
			return tell(c, 429, "Too many requests from this address. Wait a minute.")
		}
		var in struct{ Ticket string }
		if err := read(c, 4<<10, &in); err != nil {
			return err
		}
		var out Row
		err := s.in(func(tx store) error {
			p, err := tx.One("SELECT * FROM pairings WHERE ticket=? AND expires_at>?", platform.Hash(in.Ticket), platform.Now())
			if err != nil {
				return err
			}
			if p == nil {
				out = nil
				return nil
			}
			if p.I("user_id") == 0 {
				out = Row{"status": "wait"}
				return nil
			}
			m, err := tx.One("SELECT w.name AS team, u.name AS person FROM members m JOIN users u ON u.id=m.user_id AND u.status='active' JOIN workspaces w ON w.id=m.workspace_id WHERE m.workspace_id=? AND m.user_id=?", p.I("workspace_id"), p.I("user_id"))
			if err != nil || m == nil {
				out = nil
				return err
			}
			key := "os_" + platform.Token(24)
			if _, err := tx.Insert("devices", Row{"workspace_id": p.I("workspace_id"), "user_id": p.I("user_id"), "name": p.S("name"), "key": platform.Hash(key), "created_at": platform.Now()}); err != nil {
				return err
			}
			out = Row{"status": "yes", "key": key, "device": p.S("name"), "team": m.S("team"), "person": m.S("person")}
			return tx.Run("DELETE FROM pairings WHERE id=?", p.I("id"))
		})
		if err != nil {
			return err
		}
		if out == nil {
			return tell(c, 410, "This code is no longer valid. Begin again.")
		}
		return c.JSON(200, out)
	})
	s.device("POST /api/v1/device/bye", "viewer", func(c *ctx, d device) error {
		if err := s.revoke(c, d.id, d.name); err != nil {
			return err
		}
		return c.JSON(200, Row{"ok": true})
	})
	s.device("GET /api/v1/device/settings", "viewer", func(c *ctx, _ device) error {
		out, err := s.settings(c)
		if err != nil {
			return err
		}
		return c.JSON(200, out)
	})

	a := s.a
	a.Member("GET /app/devices", "viewer", func(c *ctx) error {
		q, args := "", []any{c.WSID()}
		if !c.Can("manager") {
			q, args = " AND d.user_id=?", append(args, c.UID())
		}
		rs, err := a.DB.All("SELECT d.id,d.name,d.created_at,d.seen_at,d.user_id,u.name AS person FROM devices d JOIN users u ON u.id=d.user_id WHERE d.workspace_id=? AND d.revoked_at IS NULL"+q+" ORDER BY d.user_id<>"+c.User.S("id")+", d.id DESC", args...)
		if err != nil {
			return err
		}
		return c.Render("devices", Row{"Title": "Computers", "Rows": rs, "Base": a.Cfg.BaseURL})
	})
	a.Member("GET /app/devices/connect", "viewer", func(c *ctx) error {
		return c.Render("connect", Row{"Title": "Connect a computer", "Base": a.Cfg.BaseURL})
	})
	a.Member("POST /app/devices/connect", "viewer", func(c *ctx) error {
		if !a.Allow("code:"+c.User.S("id"), 10, 10*time.Minute) {
			return userErr("Too many codes were tried. Wait ten minutes.")
		}
		p, err := a.DB.One("SELECT * FROM pairings WHERE code=? AND user_id=0 AND expires_at>?", cleanCode(c.F("code")), platform.Now())
		if err != nil {
			return err
		}
		if p == nil {
			return userErr("No computer is waiting with this code. Codes are valid for ten minutes.")
		}
		if c.F("sure") != "yes" {
			return c.Render("connect", Row{"Title": "Connect a computer", "P": p, "Base": a.Cfg.BaseURL})
		}
		n, err := a.DB.Changed("UPDATE pairings SET workspace_id=?, user_id=? WHERE id=? AND user_id=0", c.WSID(), c.UID(), p.I("id"))
		if err != nil {
			return err
		}
		if n == 0 {
			return userErr("This code was used already.")
		}
		c.Audit("device.connect", p.S("name"))
		return c.Go("/app/devices", "The program on this computer goes on by itself in a moment.")
	})
	a.Member("POST /app/devices/{id}/revoke", "viewer", func(c *ctx) error {
		d, err := a.Record("devices", c.WSID(), c.ID("id"))
		if err != nil {
			return err
		}
		if d.I("user_id") != c.UID() && !c.Can("manager") {
			return platform.ErrNotFound
		}
		if err := s.revoke(c, d.I("id"), d.S("name")); err != nil {
			return err
		}
		return c.Go("/app/devices", "Disconnected. The key of this computer stopped working.")
	})
}

func (s *service) revoke(c *ctx, id int64, name string) error {
	if _, err := s.a.DB.Run("UPDATE devices SET revoked_at=? WHERE id=? AND revoked_at IS NULL", platform.Now(), id); err != nil {
		return err
	}
	s.flights.stopDevice(id)
	c.Audit("device.revoke", name)
	return nil
}

// settings is what a computer gets: rules, names of models, approved recipes. No key and no address of a service is in it.
func (s *service) settings(c *ctx) (link.Settings, error) {
	ws := c.WSID()
	out := link.Settings{Team: c.WS.S("name"), Person: c.User.S("name"), Rules: []tree.Rule{}, Models: []link.Offer{}, Recipes: []link.Recipe{}}
	rs, err := s.a.DB.All("SELECT * FROM rules WHERE workspace_id=? ORDER BY id", ws)
	if err != nil {
		return out, err
	}
	for _, r := range rs {
		out.Rules = append(out.Rules, tree.Rule{Match: r.S("pattern"), Say: r.S("say"), Note: r.S("note")})
	}
	if c.Can("editor") {
		ms, err := s.a.DB.All("SELECT m.* FROM models m JOIN connections n ON n.id=m.connection AND n.workspace_id=m.workspace_id WHERE m.workspace_id=? AND m.state='active' AND n.state='active' ORDER BY m.id", ws)
		if err != nil {
			return out, err
		}
		for _, m := range ms {
			out.Models = append(out.Models, link.Offer{Name: m.S("label"), About: m.S("about"), Window: int(m.I("window")), Most: int(m.I("max_out"))})
		}
	}
	cs, err := s.a.DB.All("SELECT r.id AS rid,v.* FROM recipes r JOIN versions v ON v.recipe_id=r.id AND v.n=r.live WHERE r.workspace_id=? AND v.status='approved' ORDER BY r.name", ws)
	if err != nil {
		return out, err
	}
	for _, r := range cs {
		j, err := job.Read([]byte(r.S("job")))
		if err != nil { // written by an earlier version
			continue
		}
		out.Recipes = append(out.Recipes, link.Recipe{ID: r.I("rid"), Version: int(r.I("n")), Job: j})
	}
	out.Spent, out.Ceiling = spent(s.a.DB, ws, c.UID(), month(s.now())), ceiling(s.a.DB, ws, c.UID())
	pol := s.policy(ws)
	out.Alone, out.Names = pol.Alone, pol.Names
	return out, nil
}
