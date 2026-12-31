// Package link talks to the server of a team: settings, questions to models that
// go through it, recipes that are proposed, and reports a person wants to share.
package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/ask"
	"github.com/imranbru99/openwork-alternative-source-code/internal/home"
	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
)

// Recipe is a shared recipe in its approved version.
type Recipe struct {
	ID      int64   `json:"id"`
	Version int     `json:"version"`
	Job     job.Job `json:"job"`
}

// Offer is a model of the team.
type Offer struct {
	Name   string `json:"name"`
	About  string `json:"about"`
	Window int    `json:"window"`
	Most   int    `json:"most"`
}

// Settings is what a team gives to a device.
type Settings struct {
	Team    string      `json:"team"`
	Person  string      `json:"person"`
	Rules   []tree.Rule `json:"rules"`
	Models  []Offer     `json:"models"`
	Recipes []Recipe    `json:"recipes"`
	Spent   int64       `json:"spent"`   // millionths of a dollar this month
	Ceiling int64       `json:"ceiling"` // -1 without one
	Alone   bool        `json:"alone"`   // jobs may run at their time without a yes
	Names   bool        `json:"names"`   // only names of files may go to a model, no contents
}

// Team is the connection.
type Team struct {
	home *home.Home
	srv  home.Server
	Now  Settings
	Old  bool // the settings are from an earlier time, because the server did not answer
	wait time.Duration
}

// Open uses the saved connection. It returns nil when there is none.
func Open(h *home.Home) (*Team, error) {
	s, err := h.Server()
	if err != nil || s == nil {
		return nil, err
	}
	t := &Team{home: h, srv: *s, wait: time.Second}
	if err := h.Load(kept, &t.Now); err != nil { // the rules hold from the first moment, also without the server
		return nil, err
	}
	t.Now.tidy()
	return t, nil
}

// URL is the address of the server.
func (t *Team) URL() string { return t.srv.URL }

// ErrRevoked says that the server does not know this device any more.
var ErrRevoked = errors.New("this device was disconnected from the team; connect it again under Team")

type problem struct {
	Error string `json:"error"`
}

func (t *Team) request(ctx context.Context, method, path string, in any) (*http.Request, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	rq, err := http.NewRequestWithContext(ctx, method, t.srv.URL+path, body)
	if err != nil {
		return nil, err
	}
	rq.Header.Set("Authorization", "Bearer "+t.srv.Key)
	if in != nil {
		rq.Header.Set("Content-Type", "application/json")
	}
	return rq, nil
}

func (t *Team) do(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rq, err := t.request(ctx, method, path, in)
	if err != nil {
		return err
	}
	return answer(rq, out)
}

func answer(rq *http.Request, out any) error {
	rs, err := ask.Client(30 * time.Second).Do(rq)
	if err != nil {
		return ask.Unreachable("the server of the team", err)
	}
	defer func() { _ = rs.Body.Close() }()
	if rs.StatusCode >= 300 {
		return refused(rs)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(rs.Body, 8<<20)).Decode(out); err != nil {
		return errors.New("the server of the team sent something this program cannot read")
	}
	return nil
}

func refused(rs *http.Response) error {
	if rs.StatusCode == http.StatusUnauthorized {
		return ErrRevoked
	}
	var p problem
	_ = json.NewDecoder(io.LimitReader(rs.Body, 64<<10)).Decode(&p)
	if p.Error == "" {
		return fmt.Errorf("the server of the team answered with %d", rs.StatusCode)
	}
	return &ask.Trouble{Text: plain.Cut(plain.Line(p.Error), 400)}
}

const kept = "team.json"

// Refresh fetches the settings. When the server does not answer, the last ones
// stay in force, above all the rules. When the device was revoked, they are gone.
func (t *Team) Refresh(ctx context.Context) error {
	var s Settings
	err := t.do(ctx, http.MethodGet, "/api/v1/device/settings", nil, &s)
	if err != nil {
		if errors.Is(err, ErrRevoked) {
			t.Now = Settings{Team: t.Now.Team, Rules: t.Now.Rules, Names: t.Now.Names}
			t.Old = true
			return err
		}
		t.Old = true
		return err
	}
	s.tidy()
	t.Now, t.Old = s, false
	return t.home.Save(kept, s)
}

// tidy drops what does not have the expected form. A server can only make rules stricter.
func (s *Settings) tidy() {
	s.Team, s.Person = plain.Cut(plain.Line(s.Team), 60), plain.Cut(plain.Line(s.Person), 60)
	rs := s.Rules[:0:0]
	for _, r := range s.Rules {
		if r.Check() == nil {
			r.Note, r.Team = plain.Cut(plain.Line(r.Note), 120), true
			rs = append(rs, r)
		}
	}
	s.Rules = rs
	for i := range s.Models {
		m := &s.Models[i]
		m.Name, m.About = plain.Cut(plain.Line(m.Name), 40), plain.Cut(plain.Line(m.About), 120)
	}
	cs := s.Recipes[:0:0]
	for _, r := range s.Recipes {
		if r.Job.Check() == nil {
			cs = append(cs, r)
		}
	}
	s.Recipes = cs
}

// Models returns the models that can be asked through the server.
func (t *Team) Models() (out []ask.Model) {
	for _, o := range t.Now.Models {
		out = append(out, &relay{t, o})
	}
	return out
}

type relay struct {
	t *Team
	o Offer
}

func (r *relay) Info() ask.Info {
	return ask.Info{Name: r.o.Name, From: r.t.Now.Team, Window: max(r.o.Window, 4000), Most: max(r.o.Most, 256)}
}

// Ask sends a question through the server. If the connection breaks, the answer
// is fetched from the server, where it goes on being written. The question is never sent a second time.
func (r *relay) Ask(ctx context.Context, q ask.Request) (ask.Reply, error) {
	in := map[string]any{"model": r.o.Name, "messages": q.Messages, "max_tokens": q.Most}
	rq, err := r.t.request(ctx, http.MethodPost, "/api/v1/device/ask", in)
	if err != nil {
		return ask.Reply{}, err
	}
	rq.Header.Set("X-Request-ID", q.ID)
	rq.Header.Set("Accept", "text/event-stream")
	out, err := r.read(rq)
	return r.wait(ctx, q.ID, out, err)
}

// Late fetches the answer to a question that was sent before, by its number. It never asks again.
func (r *relay) Late(ctx context.Context, id string) (ask.Reply, error) {
	return r.wait(ctx, id, ask.Reply{}, &ask.Trouble{Text: "the answer has not arrived", Lost: true})
}

func (r *relay) wait(ctx context.Context, id string, out ask.Reply, err error) (ask.Reply, error) {
	var tr *ask.Trouble
	for try := 0; errors.As(err, &tr) && tr.Lost && ctx.Err() == nil && try < 40; try++ {
		select {
		case <-ctx.Done():
		case <-time.After(r.t.wait):
		}
		again, e := r.t.request(ctx, http.MethodGet, "/api/v1/device/ask/"+url.PathEscape(id), nil)
		if e != nil {
			return out, e
		}
		var late ask.Reply
		late, err = r.read(again)
		var st waiting
		if errors.As(err, &st) {
			err = tr
			continue
		}
		if err == nil {
			return late, nil
		}
		if e := new(ask.Trouble); !errors.As(err, &e) {
			break
		}
		// could not be reached: the server may be starting again
		if e := new(ask.Trouble); errors.As(err, &e) && e.Cause != nil && ctx.Err() == nil {
			e.Lost, err = true, e
			tr = e
			continue
		}
		break
	}
	if ctx.Err() != nil {
		r.stop(id)
		err = &ask.Trouble{Text: "stopped", Cause: ask.ErrStopped}
	}
	return out, err
}

type waiting struct{}

func (waiting) Error() string { return "the answer is still being written" }

func (r *relay) read(rq *http.Request) (ask.Reply, error) {
	rs, err := ask.Client(6 * time.Minute).Do(rq)
	if err != nil {
		return ask.Reply{}, ask.Unreachable("the server of the team", err)
	}
	defer func() { _ = rs.Body.Close() }()
	if rs.StatusCode == http.StatusAccepted {
		return ask.Reply{}, waiting{}
	}
	if rs.StatusCode != http.StatusOK {
		return ask.Reply{}, refused(rs)
	}
	var cost struct{ Cost, Left int64 }
	cost.Left = -1
	var bad error
	out, err := ask.ReadStream(rs.Body, rs.Header.Get("Content-Type"), func(string) {}, func(event, data string) {
		switch event {
		case "onionskin":
			_ = json.Unmarshal([]byte(data), &cost)
		case "problem":
			var p problem
			if json.Unmarshal([]byte(data), &p) == nil && p.Error != "" {
				bad = &ask.Trouble{Text: plain.Cut(plain.Line(p.Error), 400)}
			}
		}
	})
	out.Usage.Micro, out.Usage.Left = cost.Cost, cost.Left
	if bad != nil {
		return out, bad
	}
	return out, err
}

func (r *relay) stop(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = r.t.do(ctx, http.MethodPost, "/api/v1/device/ask/"+url.PathEscape(id)+"/stop", struct{}{}, nil)
}

// Report is what a person tells the team about a run.
type Report struct {
	Title string   `json:"title"`
	Kind  string   `json:"kind"`
	At    int64    `json:"at"`
	Good  int      `json:"good"`
	Bad   int      `json:"bad"`
	Text  string   `json:"text"`
	Lines []string `json:"lines"`
}

// Share sends a report and returns its address on the server.
func (t *Team) Share(ctx context.Context, r Report) (string, error) {
	var out struct{ URL string }
	err := t.do(ctx, http.MethodPost, "/api/v1/device/report", r, &out)
	return plain.Line(out.URL), err
}

// Propose sends a recipe as a draft. Somebody else has to approve it before others get it.
func (t *Team) Propose(ctx context.Context, j job.Job) (string, error) {
	var out struct{ URL string }
	err := t.do(ctx, http.MethodPost, "/api/v1/device/recipe", j, &out)
	return plain.Line(out.URL), err
}

// Leave disconnects this device on both sides.
func (t *Team) Leave(ctx context.Context) error {
	err := t.do(ctx, http.MethodPost, "/api/v1/device/bye", struct{}{}, nil)
	if e := t.home.Forget(); e != nil {
		return e
	}
	_ = t.home.Save(kept, Settings{})
	if errors.Is(err, ErrRevoked) {
		return nil
	}
	return err
}

// Pairing is an open request to connect this computer.
type Pairing struct {
	base   string
	Code   string `json:"code"`
	URL    string `json:"url"`
	Ticket string `json:"ticket"`
	Every  int    `json:"every"`
	For    int    `json:"for"`
}

// Address checks the address of a server.
func Address(s string) (string, error) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("this is not the address of a server; it looks like https://files.example.com")
	}
	if h := u.Hostname(); u.Scheme == "http" && h != "localhost" && h != "127.0.0.1" && h != "::1" {
		return "", errors.New("the connection must be encrypted: use https:// (http:// is only for this computer)")
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}

// Begin asks a server for a code that a signed-in person types there.
func Begin(ctx context.Context, address, device string) (*Pairing, error) {
	base, err := Address(address)
	if err != nil {
		return nil, err
	}
	t := &Team{srv: home.Server{URL: base}}
	p := &Pairing{base: base}
	if err := t.do(ctx, http.MethodPost, "/api/v1/device/begin", map[string]string{"name": device}, p); err != nil {
		return nil, err
	}
	p.Code, p.URL = plain.Line(p.Code), base+"/app/devices/connect"
	if p.Every < 1 || p.Every > 30 {
		p.Every = 3
	}
	if p.For < 30 || p.For > 3600 {
		p.For = 600
	}
	return p, nil
}

// Wait waits until somebody has typed the code, and keeps the key.
func (p *Pairing) Wait(ctx context.Context, h *home.Home) (*Team, error) {
	end := time.Now().Add(time.Duration(p.For) * time.Second)
	t := &Team{srv: home.Server{URL: p.base}, home: h, wait: time.Second}
	for time.Now().Before(end) {
		var out struct{ Status, Key, Device, Team, Person string }
		err := t.do(ctx, http.MethodPost, "/api/v1/device/poll", map[string]string{"ticket": p.Ticket}, &out)
		var tr *ask.Trouble
		if err != nil && (!errors.As(err, &tr) || tr.Cause == nil || ctx.Err() != nil) {
			return nil, err
		}
		if err == nil && out.Status == "yes" && out.Key != "" {
			t.srv = home.Server{URL: p.base, Key: out.Key, Device: plain.Line(out.Device), Team: plain.Line(out.Team), Person: plain.Line(out.Person)}
			if err := h.Save("server.json", t.srv); err != nil {
				return nil, err
			}
			return t, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(p.Every) * time.Second):
		}
	}
	return nil, errors.New("nobody typed the code in time; begin again")
}
