// Package app is the server of a team that works with Onionskin: computers, folder
// rules, models behind one door, recipes and reports. It has no way to read or
// change a file on anybody's computer.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
)

type (
	// Row is a database record.
	Row = platform.Row
	ctx = platform.Ctx
)

func userErr(s string) error { return platform.UserError(s) }

const schema = `
CREATE TABLE IF NOT EXISTS devices(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, key TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL, seen_at INTEGER NOT NULL DEFAULT 0, revoked_at INTEGER);
CREATE INDEX IF NOT EXISTS devices_ws ON devices(workspace_id,user_id);
CREATE TABLE IF NOT EXISTS pairings(id INTEGER PRIMARY KEY, ticket TEXT NOT NULL UNIQUE, code TEXT NOT NULL UNIQUE, name TEXT NOT NULL, ip TEXT NOT NULL, workspace_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, expires_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS asks(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, device_id INTEGER NOT NULL, rid TEXT NOT NULL, month TEXT NOT NULL, model TEXT NOT NULL, status TEXT NOT NULL,
 reserved INTEGER NOT NULL, cost INTEGER NOT NULL DEFAULT 0, tokens_in INTEGER NOT NULL DEFAULT 0, tokens_out INTEGER NOT NULL DEFAULT 0, guessed INTEGER NOT NULL DEFAULT 0, say TEXT NOT NULL DEFAULT '', answer TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, ended_at INTEGER, UNIQUE(device_id,rid));
CREATE INDEX IF NOT EXISTS asks_month ON asks(workspace_id,month,user_id);
CREATE TABLE IF NOT EXISTS recipes(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, name TEXT NOT NULL, live INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, UNIQUE(workspace_id,name));
CREATE TABLE IF NOT EXISTS versions(id INTEGER PRIMARY KEY, recipe_id INTEGER NOT NULL REFERENCES recipes(id) ON DELETE CASCADE, n INTEGER NOT NULL, user_id INTEGER NOT NULL, kind TEXT NOT NULL, about TEXT NOT NULL, job TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'draft', decided_by INTEGER NOT NULL DEFAULT 0, say TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, decided_at INTEGER, UNIQUE(recipe_id,n));
CREATE TABLE IF NOT EXISTS reports(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, device TEXT NOT NULL, title TEXT NOT NULL, kind TEXT NOT NULL, done_at INTEGER NOT NULL, good INTEGER NOT NULL, bad INTEGER NOT NULL, text TEXT NOT NULL, lines TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS reports_ws ON reports(workspace_id,id);
CREATE TABLE IF NOT EXISTS remarks(id INTEGER PRIMARY KEY, report_id INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS policies(workspace_id INTEGER PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE, ceiling INTEGER NOT NULL DEFAULT -1, alone INTEGER NOT NULL DEFAULT 1, names INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS ceilings(workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, amount INTEGER NOT NULL, PRIMARY KEY(workspace_id,user_id)) WITHOUT ROWID;
`

type service struct {
	a       *platform.App
	bg      context.Context
	client  *http.Client
	flights *flights
	now     func() time.Time
	linger  time.Duration // how long a request for a finished answer may wait
}

// Setup adds the tables, pages and background work of the application.
func Setup(bg context.Context, a *platform.App) error {
	s, err := prepare(bg, a)
	if err != nil {
		return err
	}
	a.Every(bg, time.Minute, func(context.Context) { s.tidy() })
	return nil
}

func month(t time.Time) string { return t.UTC().Format("2006-01") }

func prepare(bg context.Context, a *platform.App) (*service, error) {
	s := &service{a: a, bg: bg, client: relayClient(a.Cfg.AllowPrivateNet), flights: newFlights(), now: time.Now, linger: 20 * time.Second}
	if _, err := a.DB.Exec(schema); err != nil {
		return nil, err
	}
	if err := s.modules(); err != nil {
		return nil, err
	}
	s.deviceRoutes()
	s.relayRoutes()
	s.recipeRoutes()
	s.reportRoutes()
	s.usageRoutes()
	a.Dashboard = s.desk
	a.Starter = s.starter
	// A question that was out when the server stopped is lost. It may have been paid for, so its reserve is booked, and it is never sent again.
	_, err := a.DB.Run("UPDATE asks SET status='lost', cost=reserved, guessed=1, ended_at=?, say='The server was started again while the model was answering. The answer is lost, and the question was not sent a second time.' WHERE status='out'", platform.Now())
	return s, err
}

// tidy removes what has served its time.
func (s *service) tidy() {
	n := s.now().Unix()
	_, _ = s.a.DB.Run("UPDATE asks SET answer='' WHERE answer<>'' AND ended_at<?", n-600)
	_, _ = s.a.DB.Run("DELETE FROM pairings WHERE expires_at<?", n)
	const gone = " NOT EXISTS(SELECT 1 FROM members m WHERE m.workspace_id=t.workspace_id AND m.user_id=t.user_id)"
	_, _ = s.a.DB.Run("UPDATE devices AS t SET revoked_at=? WHERE revoked_at IS NULL AND"+gone, n)
	_, _ = s.a.DB.Run("DELETE FROM ceilings AS t WHERE" + gone)
}

// in runs changes that belong together.
func (s *service) in(fn func(store) error) error {
	tx, err := s.a.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(store{tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func single(v, what string, most int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", userErr(what + " is missing.")
	}
	if plain.Line(v) != v || strings.ContainsAny(v, "\r\n") {
		return "", userErr(what + " has signs that cannot be seen or a line break in it.")
	}
	if len([]rune(v)) > most {
		return "", userErr(fmt.Sprintf("%s has room for %d characters.", what, most))
	}
	return v, nil
}

func (s *service) modules() error {
	for _, r := range []*platform.Resource{
		{Key: "connections", Title: "Connections", Singular: "connection", Icon: "plug", Write: "manager",
			Desc: "The services that run your models. Their keys stay on this server, encrypted. No other computer ever gets one.",
			Fields: []platform.Field{
				{Name: "title", Label: "Name", Type: "text", Required: true, List: true},
				{Name: "url", Label: "Address", Type: "url", Required: true, List: true, Min: "manager", Help: "Up to /v1, for example https://models.example.com/v1. When the address changes, the key has to be typed again."},
				{Name: "secret", Label: "Key", Type: "secret", Min: "manager"},
				{Name: "state", Label: "State", Type: "select", Options: []string{"active", "paused"}, Default: "active", List: true},
			},
			Check: func(_ *ctx, r Row) error {
				t, err := single(r.S("title"), "The name", 60)
				if err != nil {
					return err
				}
				u := strings.TrimRight(r.S("url"), "/")
				if strings.ContainsAny(u, "?#@ ") {
					return userErr("The address must be plain, without a question mark, a user name or a space.")
				}
				r["title"], r["url"] = t, u
				return nil
			}},
		{Key: "models", Title: "Models", Singular: "model", Icon: "brain", Write: "manager",
			Desc: "What people can choose in the program on their computers. The prices are used for the ceilings, so take them from the price list of the service.",
			Fields: []platform.Field{
				{Name: "label", Label: "Name in the program", Type: "text", Required: true, List: true, Help: "Short and without spaces, for example quick or thorough."},
				{Name: "connection", Label: "Connection", Type: "ref", Ref: "connections", Required: true, List: true},
				{Name: "model", Label: "Name at the service", Type: "text", Required: true, List: true},
				{Name: "about", Label: "What it is good for", Type: "text"},
				{Name: "window", Label: "Tokens that fit", Type: "number", Default: "128000", Help: "The question and the answer together."},
				{Name: "max_out", Label: "Longest answer in tokens", Type: "number", Default: "8000"},
				{Name: "price_in", Label: "Dollars for a million tokens sent", Type: "money", Default: "0", List: true},
				{Name: "price_out", Label: "Dollars for a million tokens written", Type: "money", Default: "0", List: true},
				{Name: "state", Label: "State", Type: "select", Options: []string{"active", "paused"}, Default: "active", List: true},
			},
			Check: func(c *ctx, r Row) error {
				l, err := single(r.S("label"), "The name", 40)
				if err != nil {
					return err
				}
				if strings.ContainsAny(l, " /") {
					return userErr("The name must not have a space or a slash in it.")
				}
				m, err := single(r.S("model"), "The name at the service", 200)
				if err != nil {
					return err
				}
				if w := r.I("window"); w < 4000 || w > 10_000_000 {
					return userErr("The tokens that fit must be between 4,000 and 10,000,000.")
				}
				if o := r.I("max_out"); o < 256 || o > 200_000 || o > r.I("window")/2 {
					return userErr("The longest answer must be at least 256 tokens and at most half of what fits.")
				}
				if r.I("price_in") > 100_000_00 || r.I("price_out") > 100_000_00 {
					return userErr("A price above 100,000 dollars for a million tokens cannot be right.")
				}
				other, err := s.a.DB.All("SELECT id,label FROM models WHERE workspace_id=? AND id<>?", c.WSID(), r.I("id"))
				for _, o := range other {
					if strings.EqualFold(o.S("label"), l) {
						return userErr("There is a model with this name already.")
					}
				}
				r["label"], r["model"] = l, m
				return err
			}},
		{Key: "rules", Title: "Rules", Singular: "rule", Icon: "shield", Write: "manager",
			Desc: "Which files a job may not touch, in every folder on every connected computer. A rule can only make things stricter: the server cannot start a job, widen a folder or lift a rule somebody has set for themself.",
			Fields: []platform.Field{
				{Name: "pattern", Label: "Files or folder", Type: "text", Required: true, List: true, Help: "Contracts/** is everything below a folder, *.key is every file with this ending. The path begins in the chosen folder."},
				{Name: "say", Label: "Rule", Type: "select", Options: []string{"never", "read", "private"}, Default: "read", List: true, Help: "never: not even looked at. read: stays where it is and as it is. private: nothing about it goes to a language model."},
				{Name: "note", Label: "Reason", Type: "text", List: true, Help: "People see it next to the rule."},
			},
			Check: func(c *ctx, r Row) error {
				p, err := single(r.S("pattern"), "The pattern", 300)
				if err != nil {
					return err
				}
				if len([]rune(r.S("note"))) > 120 {
					return userErr("The reason has room for 120 characters.")
				}
				if err := (tree.Rule{Match: p, Say: r.S("say")}).Check(); err != nil {
					return userErr("This rule cannot be used: " + err.Error() + ".")
				}
				if r.I("id") == 0 && s.a.DB.Int("SELECT COUNT(*) FROM rules WHERE workspace_id=?", c.WSID()) >= 300 {
					return userErr("There is room for 300 rules.")
				}
				r["pattern"] = p
				return nil
			}},
	} {
		if err := s.a.AddResource(r); err != nil {
			return err
		}
	}
	return nil
}

type policy struct {
	Ceiling int64 // cents, -1 without one
	Alone   bool  // jobs may run at their time without a yes
	Names   bool  // no contents of files may go to a model
}

func (s *service) policy(ws int64) policy {
	r, _ := s.a.DB.One("SELECT * FROM policies WHERE workspace_id=?", ws)
	if r == nil {
		return policy{-1, true, false}
	}
	return policy{r.I("ceiling"), r.B("alone"), r.B("names")}
}

type looker interface {
	One(q string, args ...any) (Row, error)
	Int(q string, args ...any) int64
}

// ceiling is what a person may spend in a month, in millionths of a dollar, -1 without a limit.
func ceiling(db looker, ws, uid int64) int64 {
	r, _ := db.One("SELECT amount AS n FROM ceilings WHERE workspace_id=? AND user_id=?", ws, uid)
	if r == nil {
		r, _ = db.One("SELECT ceiling AS n FROM policies WHERE workspace_id=?", ws)
	}
	if r == nil || r.I("n") < 0 {
		return -1
	}
	return r.I("n") * 10_000
}

// spent counts what is still out with its full reserve.
func spent(db looker, ws, uid int64, m string) int64 {
	return db.Int("SELECT SUM(CASE status WHEN 'out' THEN reserved ELSE cost END) FROM asks WHERE workspace_id=? AND month=? AND user_id=?", ws, m, uid)
}

// starter gives a new workspace a few rules that rarely annoy anybody.
func (s *service) starter(ws, owner int64) error {
	n := platform.Now()
	for _, r := range [][3]string{{"*.key", "never", "Keys stay where their programs look for them"}, {"Contracts/**", "read", "Signed papers keep their place and their name"}} {
		if _, err := s.a.DB.Insert("rules", Row{"workspace_id": ws, "created_by": owner, "created_at": n, "updated_at": n, "pattern": r[0], "say": r[1], "note": r[2]}); err != nil {
			return err
		}
	}
	return nil
}

// dollars writes millionths of a dollar.
func dollars(n int64) string {
	if n < 0 {
		return "–"
	}
	if n > 0 && n < 10_000 {
		return "less than $0.01"
	}
	return fmt.Sprintf("$%d.%02d", (n+5000)/1_000_000, (n+5000)%1_000_000/10_000)
}

func asUser(err error) (string, bool) {
	var u platform.UserError
	if errors.As(err, &u) {
		return u.Error(), true
	}
	return "", false
}
