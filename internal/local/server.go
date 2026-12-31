// Package local is the program on a person's own computer. It shows its pages
// in the browser, listens on this computer only, and is the only part that
// reads or changes files.
package local

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/ask"
	"github.com/imranbru99/openwork-alternative-source-code/internal/home"
	"github.com/imranbru99/openwork-alternative-source-code/internal/link"
	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
	"github.com/imranbru99/openwork-alternative-source-code/internal/work"
	"github.com/imranbru99/openwork-alternative-source-code/web"
)

//go:embed all:pages
var pages embed.FS

type row = map[string]any

// Server holds everything that is open.
type Server struct {
	Host string // address and port, exactly as the browser must name them

	home  *home.Home
	store *work.Store
	base  string // secret beginning of every address
	token string // stands in every form
	door  string // secret for a second start of the program
	bg    context.Context
	tmpl  map[string]*template.Template
	now   func() time.Time

	mu     sync.Mutex
	conf   home.Config
	keys   map[string]time.Time // keys for the first page, used once
	cookie map[string]bool
	tasks  map[string]*task
	plans  map[string]*work.Saved
	team   *link.Team
	pair   *link.Pairing
	flash  string
	bad    bool
	active string // the run that goes on
	frozen string // the plan that is about to be carried out
}

func secret() string { b := make([]byte, 20); _, _ = rand.Read(b); return hex.EncodeToString(b) }

// New prepares the program.
func New(bg context.Context, h *home.Home, host string) (*Server, error) {
	s := &Server{Host: host, home: h, store: &work.Store{Dir: h.Dir}, base: "/" + secret(), token: secret(), door: secret(), bg: bg, now: time.Now,
		keys: map[string]time.Time{}, cookie: map[string]bool{}, tasks: map[string]*task{}, plans: map[string]*work.Saved{}}
	if err := h.Load("config.json", &s.conf); err != nil {
		return nil, err
	}
	var err error
	if s.team, err = link.Open(h); err != nil {
		return nil, err
	}
	if err := s.parse(); err != nil {
		return nil, err
	}
	for _, p := range s.store.Plans() { // plans nobody came back to
		if p.Run == "" && s.now().Sub(p.Made) > 30*24*time.Hour {
			_ = s.store.Discard(p.ID)
		}
	}
	return s, nil
}

// Begin does what has to be done once the program is running.
func (s *Server) Begin() {
	go func() {
		s.refresh()
		s.late()
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for n := 0; ; n++ {
			s.clock()
			if n%30 == 29 {
				s.refresh()
			}
			select {
			case <-s.bg.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Server) refresh() {
	s.mu.Lock()
	t := s.team
	s.mu.Unlock()
	if t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.bg, 30*time.Second)
	defer cancel()
	// a copy, so that pages can go on reading the old one
	n := *t
	err := n.Refresh(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.team == t {
		s.team = &n
	}
	if errors.Is(err, link.ErrRevoked) {
		s.flash, s.bad = "This computer was disconnected from the team. The rules of the team stay in force until you connect again or remove the connection under Team.", true
	}
}

func (s *Server) save() error { return s.home.Save("config.json", s.conf) }

// Door is the secret with which a second start of the program asks for a new key.
func (s *Server) Door() string { return s.door }

// Key returns an address that opens the program once.
func (s *Server) Key() string {
	k := secret()
	s.mu.Lock()
	defer s.mu.Unlock()
	for x, t := range s.keys {
		if s.now().After(t) {
			delete(s.keys, x)
		}
	}
	s.keys[k] = s.now().Add(5 * time.Minute)
	return "http://" + s.Host + "/start?key=" + k
}

func size(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d B", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.1f KB", float64(n)/1000)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/1e9)
}

func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2 Jan 2006, 15:04")
}

func count(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (s *Server) parse() error {
	funcs := template.FuncMap{
		"size": size, "when": when, "count": count, "show": tree.Show, "add": func(a, b int) int { return a + b },
		"dir": func(p string) string {
			if d := path.Dir(p); d != "." {
				return tree.Show(d) + "/"
			}
			return ""
		},
		"place": func(p string) string { // the home folder is ~, as in most programs
			if h, err := os.UserHomeDir(); err == nil && h != "/" && strings.HasPrefix(p, h+string(filepath.Separator)) {
				p = "~" + p[len(h):]
			}
			return tree.Show(p)
		},
		"name": func(p string) string { return tree.Show(path.Base(filepath.ToSlash(p))) },
		"nano": func(n int64) string { return time.Unix(0, n).Local().Format("2 Jan 2006") },
		"dict": func(kv ...any) row {
			m := row{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"base": func() string { return s.base }, "token": func() string { return s.token },
	}
	b, err := template.New("").Funcs(funcs).ParseFS(web.FS, "templates/_job.html")
	if err == nil {
		b, err = b.ParseFS(pages, "pages/_*.html")
	}
	if err != nil {
		return err
	}
	fsn, err := fs.Glob(pages, "pages/[a-z]*.html")
	if err != nil {
		return err
	}
	s.tmpl = map[string]*template.Template{}
	for _, f := range fsn {
		c, err := b.Clone()
		if err == nil {
			c, err = c.ParseFS(pages, f)
		}
		if err != nil {
			return err
		}
		s.tmpl[strings.TrimSuffix(path.Base(f), ".html")] = c
	}
	return nil
}

type rq struct {
	http.ResponseWriter
	R *http.Request
}

func (c rq) f(k string) string { return strings.TrimSpace(c.R.FormValue(k)) }

// oops is a problem a person can read.
type oops string

func (o oops) Error() string { return string(o) }

func upper(s string) string {
	for i, r := range s {
		return strings.ToUpper(string(r)) + s[i+len(string(r)):]
	}
	return s
}

func sentence(err error) string {
	s := upper(plain.Line(err.Error()))
	if s != "" && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "?") {
		s += "."
	}
	return s
}

func (s *Server) render(c rq, page string, d row) error {
	s.mu.Lock()
	d["Flash"], d["Bad"] = s.flash, s.bad
	s.flash, s.bad = "", false
	d["Team"], d["Active"] = s.team, s.active
	d["Models"] = len(s.models()) > 0
	s.mu.Unlock()
	d["Page"] = page
	var b strings.Builder
	if err := s.tmpl[page].ExecuteTemplate(&b, "page", d); err != nil {
		return err
	}
	c.Header().Set("Content-Type", "text/html; charset=utf-8")
	if d["Wrong"] != nil {
		c.WriteHeader(http.StatusUnprocessableEntity)
	}
	_, err := c.Write([]byte(b.String()))
	return err
}

func (s *Server) say(t string) { s.mu.Lock(); s.flash, s.bad = t, false; s.mu.Unlock() }

func (s *Server) go_(c rq, to, say string) error {
	if say != "" {
		s.say(say)
	}
	http.Redirect(c, c.R, s.base+to, http.StatusSeeOther)
	return nil
}

// Handler serves the pages. Other web sites, other programs and other names for this computer get nothing.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	page := func(p string, h func(rq) error) {
		method, at, _ := strings.Cut(p, " ")
		m.HandleFunc(method+" "+s.base+at, func(w http.ResponseWriter, r *http.Request) {
			c := rq{w, r}
			if err := h(c); err != nil {
				s.fail(c, err)
			}
		})
	}
	s.routes(page)
	static, _ := fs.Sub(web.FS, "static")
	own, _ := fs.Sub(pages, "pages")
	for _, f := range []string{"base.css", "theme.css", "icon.svg"} {
		m.HandleFunc("GET "+s.base+"/static/"+f, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, static, f) })
	}
	for _, f := range []string{"local.css", "local.js"} {
		m.HandleFunc("GET "+s.base+"/static/"+f, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, own, f) })
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin") // with no-referrer browsers send forms without their origin
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if r.Host != s.Host { // another name that leads here, for example from a hostile name server
			http.Error(w, "Open this program with the address it has shown.", http.StatusMisdirectedRequest)
			return
		}
		site := r.Header.Get("Sec-Fetch-Site")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/start":
			s.start(w, r)
			return
		case r.Method == http.MethodPost && r.URL.Path == "/key":
			if r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Door")), []byte(s.door)) != 1 {
				http.Error(w, "No.", http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(s.Key()))
			return
		case site == "cross-site" || site == "same-site":
			http.Error(w, "Another web site must not open this.", http.StatusForbidden)
			return
		}
		k, err := r.Cookie("onionskin")
		s.mu.Lock()
		in := err == nil && s.cookie[k.Value]
		s.mu.Unlock()
		if !in || !strings.HasPrefix(r.URL.Path, s.base+"/") {
			http.Error(w, "This page belongs to a program on this computer. Start Onionskin again to open it.", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			if r.Method != http.MethodPost || r.Header.Get("Origin") != "http://"+s.Host {
				http.Error(w, "This did not come from the program's own page.", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
			if r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(r.PostFormValue("token")), []byte(s.token)) != 1 {
				http.Error(w, "This form is from an earlier time. Go back and load the page again.", http.StatusForbidden)
				return
			}
		}
		m.ServeHTTP(w, r)
	})
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	k := r.URL.Query().Get("key")
	s.mu.Lock()
	until, ok := s.keys[k]
	delete(s.keys, k)
	ok = ok && s.now().Before(until)
	id := secret()
	if ok {
		s.cookie[id] = true
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "This address was used already or is too old. Start Onionskin again to get a new one.", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "onionskin", Value: id, Path: s.base, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	// a page in between, because a strict cookie is not sent when another program has opened the address
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Refresh", "0;url="+s.base+"/")
	_, _ = fmt.Fprintf(w, `<!doctype html><title>Onionskin</title><a href="%s/">Open Onionskin</a>`, s.base)
}

func (s *Server) fail(c rq, err error) {
	code, t := http.StatusInternalServerError, "Something went wrong in the program: "+err.Error()
	var o oops
	var tr *ask.Trouble
	switch {
	case errors.As(err, &o):
		code, t = http.StatusUnprocessableEntity, sentence(o)
	case errors.As(err, &tr):
		code, t = http.StatusBadGateway, sentence(tr)
	case errors.Is(err, fs.ErrNotExist):
		code, t = http.StatusNotFound, "This does not exist any more."
	default:
		slog.Error("page", "path", strings.TrimPrefix(c.R.URL.Path, s.base), "err", err)
	}
	if c.Header().Get("Content-Type") != "" {
		return
	}
	if c.R.Header.Get("Accept") == "application/json" {
		answer(c, code, row{"error": t})
		return
	}
	c.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.WriteHeader(code)
	var b strings.Builder
	if s.tmpl["error"].ExecuteTemplate(&b, "page", row{"Title": "This did not work", "Text": t, "Page": "error"}) == nil {
		_, _ = c.Write([]byte(b.String()))
	}
}

func answer(c rq, code int, v any) {
	c.Header().Set("Content-Type", "application/json")
	c.WriteHeader(code)
	_ = json.NewEncoder(c).Encode(v)
}

// task is work that takes a while.
type task struct {
	ID, Title string
	mu        sync.Mutex
	What      string
	Done, All int
	End       string // page to open when it is ready
	Err       string
	cancel    context.CancelFunc
}

func (t *task) tell(what string, done, all int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.What, t.Done, t.All = what, done, all
}

func (t *task) look() row {
	t.mu.Lock()
	defer t.mu.Unlock()
	return row{"title": t.Title, "what": t.What, "done": t.Done, "all": t.All, "end": t.End, "error": t.Err}
}

// run does something in the background and shows a page with the progress.
func (s *Server) run(title string, fn func(context.Context, *task) (string, error)) *task {
	ctx, cancel := context.WithCancel(s.bg)
	t := &task{ID: secret()[:12], Title: title, What: "Beginning", cancel: cancel}
	s.mu.Lock()
	if len(s.tasks) > 200 {
		for k, o := range s.tasks {
			if x := o.look(); x["end"] != "" || x["error"] != "" {
				delete(s.tasks, k)
			}
		}
	}
	s.tasks[t.ID] = t
	s.mu.Unlock()
	go func() {
		defer cancel()
		end, err := func() (e string, err error) {
			defer func() {
				if v := recover(); v != nil {
					slog.Error("task", "value", v)
					err = errors.New("something went wrong in the program; the details are in its window")
				}
			}()
			return fn(ctx, t)
		}()
		t.mu.Lock()
		defer t.mu.Unlock()
		if err != nil {
			if t.Err = sentence(err); errors.Is(err, context.Canceled) {
				t.Err = "Stopped."
			}
		}
		t.End = end
		if t.End == "" && err == nil {
			t.End = "/"
		}
	}()
	return t
}

// folder finds a chosen folder and the rules that hold in it.
func (s *Server) folder(id string) (home.Folder, []tree.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.conf.Folders, func(f home.Folder) bool { return f.ID == id })
	if i < 0 {
		return home.Folder{}, nil, fs.ErrNotExist
	}
	f := s.conf.Folders[i]
	return f, s.rules(f), nil
}

func (s *Server) rules(f home.Folder) []tree.Rule {
	rs := slices.Clone(f.Rules)
	if s.team != nil {
		rs = append(rs, s.team.Now.Rules...)
	}
	return rs
}

// at finds the folder of a plan or run. When it was removed from the list, the rules of the team still hold.
func (s *Server) at(dir string) (home.Folder, []tree.Rule) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.conf.Folders {
		if f.Dir == dir {
			return f, s.rules(f)
		}
	}
	return home.Folder{Dir: dir}, s.rules(home.Folder{})
}

func style(f home.Folder) value.Style { return value.Style{Decimal: f.Decimal, Order: f.Order} }

func (s *Server) addFolder(dir string) (home.Folder, error) {
	real, err := tree.Place(dir, s.home.Dir)
	if err != nil {
		return home.Folder{}, oops(err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.conf.Folders {
		if f.Dir == real {
			return f, nil
		}
	}
	f := home.Folder{ID: secret()[:10], Dir: real}
	s.conf.Folders = append(s.conf.Folders, f)
	return f, s.save()
}

// change edits the settings and saves them.
func (s *Server) change(fn func(*home.Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.conf); err != nil {
		return err
	}
	return s.save()
}

// subfolders lists what can be chosen.
func subfolders(dir string) (at string, up string, names_ []string, err error) {
	if dir == "" {
		if dir, err = os.UserHomeDir(); err != nil {
			return
		}
	}
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return "", "", nil, oops("Write the whole path of the folder, from the beginning.")
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return "", "", nil, oops("This folder cannot be opened: " + tree.Reason(err) + ".")
	}
	for _, e := range es {
		if n := e.Name(); e.IsDir() && !strings.HasPrefix(n, ".") && plain.Line(n) == n && names.Key(n) != "" {
			names_ = append(names_, n)
		}
	}
	if up = filepath.Dir(dir); up == dir {
		up = ""
	}
	return dir, up, names_, nil
}

// Listen opens a port on this computer only.
func Listen(port string) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:"+port) }
