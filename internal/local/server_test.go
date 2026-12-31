package local

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/example"
	"github.com/imranbru99/openwork-alternative-source-code/internal/home"
	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/link"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
	"github.com/imranbru99/openwork-alternative-source-code/internal/value"
)

type person struct {
	t    *testing.T
	s    *Server
	c    *http.Client
	dir  string
	home string
	stop context.CancelFunc
}

func open(t *testing.T, homeDir, dir string) *person {
	t.Helper()
	t.Setenv("ONIONSKIN_HOME", homeDir)
	h, err := home.Open()
	if err != nil {
		t.Fatal(err)
	}
	l, err := Listen("0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	s, err := New(ctx, h, l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(l) }()
	jar, _ := cookiejar.New(nil)
	p := &person{t: t, s: s, c: &http.Client{Jar: jar, Timeout: 30 * time.Second}, dir: dir, home: homeDir}
	p.stop = func() { cancel(); _ = srv.Close(); time.Sleep(50 * time.Millisecond) }
	t.Cleanup(p.stop)
	if code, b := p.raw("GET", s.Key(), nil, nil); code != 200 || !strings.Contains(b, "Open Onionskin") {
		t.Fatal(code, b)
	}
	return p
}

func begin(t *testing.T) *person {
	t.Helper()
	d := t.TempDir()
	dir := filepath.Join(d, "Shared files")
	if err := example.Write(dir); err != nil {
		t.Fatal(err)
	}
	return open(t, filepath.Join(d, "records"), dir)
}

func (p *person) raw(method, u string, form url.Values, head map[string]string) (int, string) {
	p.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	rq, err := http.NewRequest(method, u, body)
	if err != nil {
		p.t.Fatal(err)
	}
	if form != nil {
		rq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range head {
		if k == "Host" {
			rq.Host = v
			continue
		}
		rq.Header.Set(k, v)
	}
	rs, err := p.c.Do(rq)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = rs.Body.Close() }()
	b, _ := io.ReadAll(rs.Body)
	return rs.StatusCode, string(b) + "\n@@" + strings.TrimPrefix(rs.Request.URL.RequestURI(), p.s.base)
}

func (p *person) url(path string) string { return "http://" + p.s.Host + p.s.base + path }

func (p *person) get(path string) string {
	p.t.Helper()
	code, b := p.raw("GET", p.url(path), nil, nil)
	if code != 200 {
		p.t.Fatalf("%s: %d %s", path, code, plainText(b))
	}
	return b
}

// post sends a form as the page would. It waits when a task was started.
func (p *person) post(path string, kv ...string) (int, string) {
	p.t.Helper()
	f := url.Values{"token": {p.s.token}}
	for i := 0; i < len(kv); i += 2 {
		f.Add(kv[i], kv[i+1])
	}
	code, b := p.raw("POST", p.url(path), f, map[string]string{"Origin": "http://" + p.s.Host})
	for end := time.Now().Add(20 * time.Second); code == 200 && strings.HasPrefix(at(b), "/task/") && time.Now().Before(end) && !strings.Contains(b, "data-back"); {
		time.Sleep(20 * time.Millisecond)
		code, b = p.raw("GET", p.url(at(b)), nil, nil)
	}
	return code, b
}

func (p *person) ok(path string, kv ...string) string {
	p.t.Helper()
	code, b := p.post(path, kv...)
	if code != 200 || strings.HasPrefix(at(b), "/task/") {
		p.t.Fatalf("%s: %d %s", path, code, plainText(b))
	}
	return b
}

func at(b string) string { return b[strings.LastIndex(b, "\n@@")+3:] }

var tags = regexp.MustCompile(`(?s)<head>.*?</head>|<[^>]*>`)

func plainText(b string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("&#39;", "'", "&#34;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">", "&#43;", "+").Replace(tags.ReplaceAllString(b, " "))), " ")
}

func (p *person) folder() string {
	p.t.Helper()
	return strings.TrimPrefix(at(p.ok("/choose", "dir", p.dir)), "/folder/")
}

func has(t *testing.T, b string, want ...string) {
	t.Helper()
	x := plainText(b)
	for _, w := range want {
		if !strings.Contains(x, w) {
			t.Fatalf("%q is missing in: %s", w, x)
		}
	}
}

func hasNot(t *testing.T, b string, no ...string) {
	t.Helper()
	for _, w := range no {
		if strings.Contains(plainText(b), w) {
			t.Fatalf("%q must not be in: %s", w, plainText(b))
		}
	}
}

func (p *person) files() map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(p.dir, func(f string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		r, _ := filepath.Rel(p.dir, f)
		if d.IsDir() {
			out[r+"/"] = ""
			return nil
		}
		b, _ := os.ReadFile(f)
		i, _ := d.Info()
		out[r] = i.ModTime().String() + string(b)
		return nil
	})
	return out
}

func same(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

var sortInvoices = []string{"kind", "sort", "title", "File the invoices", "only", "Inbox/**", "rname", "", "rwords", "invoice", "rtype", "", "rolder", "", "rto", "Invoices/{year}", "ras", "{date} {No}", "fname", "No", "fafter", "Invoice no", "fkind", "word", "rest", ""}

func TestWholeWay(t *testing.T) {
	p := begin(t)
	before := p.files()
	has(t, p.get("/"), "Choose a folder with your files")
	has(t, p.get("/choose?dir="+url.QueryEscape(filepath.Dir(p.dir))), "Shared files")
	f := p.folder()
	has(t, p.get("/folder/"+f), "Sort and rename", "No rules yet")
	for _, k := range job.Kinds {
		p.get("/job?folder=" + f + "&kind=" + k)
	}
	args := append([]string{"folder", f, "do", "plan"}, sortInvoices...)
	wrong := slices.Clone(args)
	wrong[slices.Index(wrong, "ras")+1] = "{Nobody} knows"
	if code, b := p.post("/job", wrong...); code != 422 || !strings.Contains(b, `value="{Nobody} knows"`) || !strings.Contains(b, `value="Invoices/{year}"`) {
		t.Fatal("what was typed must come back", code, plainText(b))
	}
	b := p.ok("/job", args...)
	plan := strings.TrimPrefix(at(b), "/plan/")
	has(t, b, "File the invoices", "scan0041.pdf", "Left alone")
	if !same(before, p.files()) {
		t.Fatal("a plan must not change anything")
	}
	has(t, p.get("/plan/"+plan+"?show=left"), "IMG_2291.jpg")
	v, _ := p.s.plan(plan)
	i := slices.IndexFunc(v.Plan.Changes, func(c job.Change) bool { return c.From == "Inbox/scan0041.pdf" })
	n := fmt.Sprint(i + 1)
	code, j := p.raw("POST", p.url("/plan/"+plan+"/mark"), url.Values{"token": {p.s.token}, "n": {n}, "on": {"0"}}, map[string]string{"Origin": "http://" + p.s.Host, "Accept": "application/json"})
	if code != 200 || !strings.Contains(j, `"on":"`) || v.Plan.Changes[i].On {
		t.Fatal(code, j)
	}
	for _, c := range v.Plan.Changes {
		if !c.On && c.N != i+1 {
			p.ok("/plan/"+plan+"/mark", "n", fmt.Sprint(c.N), "on", "1", "to", fmt.Sprintf("Invoices/checked/%d%s", c.N, filepath.Ext(c.From)))
		}
	}
	if code, b := p.post("/plan/"+plan+"/mark", "n", n, "to", "../out.pdf"); code != 422 {
		t.Fatal(code, plainText(b))
	}
	has(t, p.get("/plan/"+plan+"/ready"), "Do it", "0 files are deleted")
	b = p.ok("/plan/" + plan + "/run")
	run := strings.TrimPrefix(at(b), "/run/")
	has(t, b, "changes made", "Take it all back")
	after := p.files()
	if same(before, after) || after["Inbox/scan0041.pdf"] == "" {
		t.Fatal("only the chosen changes must have happened")
	}
	if b := p.ok("/plan/" + plan + "/run"); at(b) != "/run/"+run {
		t.Fatal("a plan runs once", at(b))
	}
	has(t, p.get("/"), "File the invoices", "done")
	has(t, p.ok("/run/"+run+"/back"), "Everything is as it was before")
	if !same(before, p.files()) {
		t.Fatal("taking back must restore everything")
	}
	p.ok("/run/" + run + "/forget")
	hasNot(t, p.get("/run/"+run), "Take it all back")
}

func TestOnlyThisPage(t *testing.T) {
	p := begin(t)
	f := p.folder()
	good := map[string]string{"Origin": "http://" + p.s.Host}
	form := func() url.Values { return url.Values{"token": {p.s.token}, "do": {"remove"}} }
	target := p.url("/folder/" + f)
	bare := &http.Client{}
	with := p.c
	for name, c := range map[string]struct {
		c    *http.Client
		u    string
		f    url.Values
		h    map[string]string
		want int
	}{
		"no cookie":          {bare, target, form(), good, 403},
		"foreign origin":     {with, target, form(), map[string]string{"Origin": "https://evil.example"}, 403},
		"no origin":          {with, target, form(), nil, 403},
		"null origin":        {with, target, form(), map[string]string{"Origin": "null"}, 403},
		"no token":           {with, target, url.Values{"do": {"remove"}}, good, 403},
		"wrong token":        {with, target, url.Values{"do": {"remove"}, "token": {strings.Repeat("a", 40)}}, good, 403},
		"token in address":   {with, target + "?token=" + "x", url.Values{"do": {"remove"}}, good, 403},
		"rebound name":       {with, target, form(), map[string]string{"Host": "evil.example", "Origin": "http://evil.example"}, 421},
		"other port in host": {with, target, form(), map[string]string{"Host": "127.0.0.1:1", "Origin": "http://127.0.0.1:1"}, 421},
		"localhost":          {with, target, form(), map[string]string{"Host": "localhost:" + strings.Split(p.s.Host, ":")[1]}, 421},
		"cross-site":         {with, target, form(), map[string]string{"Origin": "http://" + p.s.Host, "Sec-Fetch-Site": "cross-site"}, 403},
		"guessed base":       {with, "http://" + p.s.Host + "/", form(), good, 403},
		"key without door":   {bare, "http://" + p.s.Host + "/key", nil, nil, 403},
		"key with origin":    {bare, "http://" + p.s.Host + "/key", nil, map[string]string{"X-Door": p.s.Door(), "Origin": "http://" + p.s.Host}, 403},
	} {
		p.c = c.c
		if code, b := p.raw("POST", c.u, c.f, c.h); code != c.want || strings.Contains(b, p.s.base) || strings.Contains(b, p.s.token) {
			t.Error(name, code, b)
		}
	}
	p.c = with
	for _, m := range []string{"PUT", "DELETE", "OPTIONS"} {
		if code, _ := p.raw(m, target, form(), good); code == 200 {
			t.Error(m)
		}
	}
	p.get("/folder/" + f) // still in the list
	k := p.s.Key()
	fresh := &person{t: t, s: p.s, c: bare}
	if code, _ := fresh.raw("GET", k, nil, nil); code != 200 {
		t.Fatal(code)
	}
	if code, b := fresh.raw("GET", k, nil, nil); code != 403 {
		t.Fatal("a key works once", code, b)
	}
	k = p.s.Key()
	p.s.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	if code, _ := fresh.raw("GET", k, nil, nil); code != 403 {
		t.Fatal("a key gets too old")
	}
	p.s.now = time.Now
	rs, err := p.c.Get(p.url("/"))
	if err != nil {
		t.Fatal(err)
	}
	_ = rs.Body.Close()
	if c := rs.Header.Get("Content-Security-Policy"); !strings.Contains(c, "default-src 'none'") || strings.Contains(c, "unsafe") || rs.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal(rs.Header)
	}
}

func TestEscaping(t *testing.T) {
	p := begin(t)
	bad := `<img src=x onerror=alert(1)>.txt`
	if err := os.WriteFile(filepath.Join(p.dir, bad), []byte("Supplier: <script>alert(2)</script>\n"), 0o600); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "a\u202Etxt.exe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := p.folder()
	b := p.ok("/job", "folder", f, "do", "plan", "kind", "collect", "title", `"><script>x</script>`, "only", "*.txt", "fname", "Supplier", "fafter", "Supplier", "fkind", "text", "mode", "fields", "out", "T.xlsx")
	b += p.get(at(b) + "?show=table")
	b += p.ok("/job", "folder", f, "do", "plan", "kind", "overview", "title", "All")
	b += p.ok("/job", "folder", f, "do", "plan", "kind", "sort", "title", "x", "only", "*", "rname", "*", "rwords", "", "rtype", "", "rolder", "", "rto", "New", "ras", "")
	if i := strings.Index(b, "\u202E"); i >= 0 {
		t.Fatalf("%q", b[max(0, i-200):i+20])
	}
	for _, no := range []string{"<img src=x", "<script>alert", "<script>x", "\u202E"} {
		if strings.Contains(b, no) {
			t.Fatalf("%q is on a page", no)
		}
	}
	has(t, b, "<img src=x onerror=alert(1)>.txt", "alert(2)")
}

func TestRulesAndPlaces(t *testing.T) {
	p := begin(t)
	for _, d := range []string{"/", p.home, filepath.Dir(p.home), "relative", filepath.Join(p.dir, "Customers.csv"), "/etc"} {
		if code, b := p.post("/choose", "dir", d); code != 422 {
			t.Error(d, code, plainText(b))
		}
	}
	f := p.folder()
	has(t, p.ok("/folder/"+f, "do", "rule", "match", "Inbox/scan*", "say", "never"), "Inbox/scan*")
	if code, _ := p.post("/folder/"+f, "do", "rule", "match", "", "say", "never"); code != 422 {
		t.Error(code)
	}
	b := p.ok("/job", append([]string{"folder", f, "do", "plan"}, sortInvoices...)...)
	hasNot(t, b, "scan0041.pdf")
	p.ok("/folder/"+f, "do", "unrule", "n", "0")
	has(t, p.ok("/folder/"+f, "do", "style", "decimal", ",", "order", "day"), "Saved")
	p.ok("/folder/"+f, "do", "remove")
	if code, _ := p.raw("GET", p.url("/folder/"+f), nil, nil); code != 404 {
		t.Error(code)
	}
}

func TestRecipesAndTimes(t *testing.T) {
	p := begin(t)
	f := p.folder()
	b := p.ok("/job", append([]string{"folder", f, "do", "keep"}, sortInvoices...)...)
	from := regexp.MustCompile(`own:[0-9a-f]+`).FindString(at(b))
	has(t, b, "Kept as a recipe", "“invoice” stands in its name or contents", "Edit the recipe")
	id := from[4:]
	_, file := p.raw("POST", p.url("/recipe/"+id), url.Values{"token": {p.s.token}, "do": {"export"}}, map[string]string{"Origin": "http://" + p.s.Host})
	file = file[:strings.LastIndex(file, "\n@@")]
	has(t, p.ok("/recipe/import", "text", file), "Taken over")
	if code, _ := p.post("/recipe/import", "text", `{"kind":"sort","run":"rm"}`); code != 422 {
		t.Error("a broken recipe was taken", code)
	}
	b = p.ok("/job", "folder", f, "from", from, "do", "plan")
	has(t, b, "scan0041.pdf")
	p.ok("/plan/" + strings.TrimPrefix(at(b), "/plan/") + "/discard")
	before := p.files()
	has(t, p.ok("/job", "folder", f, "from", from, "do", "time", "hours", "24"), "every day", "waits for your yes")
	p.s.clock()
	has(t, p.get("/times"), "waits for you")
	if !same(before, p.files()) {
		t.Fatal("a repeated job must wait for a yes")
	}
	first := p.s.conf.Times[0].Plan
	p.s.clock() // it is not due again
	if p.s.conf.Times[0].Plan != first {
		t.Fatal("it ran twice")
	}
	p.s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	p.s.clock()
	if x := p.s.conf.Times[0].Plan; x == first || x == "" {
		t.Fatal("it did not run again")
	}
	if _, err := p.s.plan(first); err == nil {
		t.Fatal("the unused plan from before must go")
	}
	p.ok("/times/"+p.s.conf.Times[0].ID, "do", "delete")
	p.ok("/job", "folder", f, "from", from, "do", "time", "hours", "24", "alone", "1")
	p.s.clock()
	has(t, p.get("/times"), "changes were made")
	if same(before, p.files()) {
		t.Fatal("it did not happen")
	}
	run := p.s.store.Runs()[0]
	p.ok("/run/" + run.ID + "/back")
	if !same(before, p.files()) {
		t.Fatal("a repeated job can be taken back too")
	}
}

// model is a service with the common form. It counts the questions.
type model struct {
	*httptest.Server
	n    atomic.Int32
	mu   sync.Mutex
	last string
	say  func(ask string) string
	hold chan struct{}
}

func newModel(t *testing.T, say func(string) string) *model {
	m := &model{say: say}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.n.Add(1)
		b, _ := io.ReadAll(r.Body)
		var in struct{ Messages []struct{ Content string } }
		_ = json.Unmarshal(b, &in)
		q := ""
		for _, x := range in.Messages {
			q += x.Content + "\n"
		}
		m.mu.Lock()
		m.last = q
		hold := m.hold
		m.mu.Unlock()
		if hold != nil {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\"}}]}\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-hold:
			case <-r.Context().Done():
			}
			return
		}
		a, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": m.say(q)}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5}})
		_, _ = w.Write(a)
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *model) asked() string { m.mu.Lock(); defer m.mu.Unlock(); return m.last }

func (p *person) own(m *model) {
	p.t.Helper()
	p.ok("/models", "name", "near", "url", m.URL+"/v1", "model", "m-1", "in", "1", "out", "2")
}

func (p *person) send(b string, kv ...string) (int, string) {
	p.t.Helper()
	parts := []string{}
	for _, x := range regexp.MustCompile(`name="part" value="(\d+)"`).FindAllStringSubmatch(b, -1) {
		parts = append(parts, "part", x[1])
	}
	return p.post(at(b), append(append(parts, "model", "own:near", "do", "send"), kv...)...)
}

func TestModelProposesJob(t *testing.T) {
	p := begin(t)
	f := p.folder()
	m := newModel(t, func(string) string {
		return "Here:\n```json\n" + `{"kind":"sort","title":"By year","sort":{"rules":[{"name":["*.pdf"],"to":"PDF/{year}"}]}}` + "\n```"
	})
	p.own(m)
	p.ok("/folder/"+f, "do", "rule", "match", "Contracts/**", "say", "private")
	b := p.ok("/ask", "folder", f, "kind", "job", "wish", "PDF files by year")
	has(t, b, "Nothing has left your computer yet", "Inbox/scan0041.pdf")
	hasNot(t, b, "Rental agreement", "NL-1187")
	if m.n.Load() != 0 {
		t.Fatal("sent before the person saw it")
	}
	code, b2 := p.send(b)
	if code != 200 || !strings.HasPrefix(at(b2), "/job?") {
		t.Fatal(code, plainText(b2))
	}
	has(t, b2, "A language model has written this job", "its name fits “*.pdf”")
	if code, _ := p.send(b); code != 422 || m.n.Load() != 1 {
		t.Fatal("a question goes out once", code, m.n.Load())
	}
	for _, bad := range []string{`{"kind":"sort","title":"x","sort":{"rules":[{"name":["*"],"to":"../../etc"}]}}`, `{"kind":"shell","cmd":"rm"}`, `I will not`, `{"kind":"sort","title":"x","only":["/etc/**"],"sort":{"rules":[{"name":["*"],"to":"C:/x"}]}}`} {
		m.say = func(string) string { return bad }
		_, b := p.send(p.ok("/ask", "folder", f, "kind", "job", "wish", "x"))
		has(t, b, "No answer that can be used")
	}
}

func TestModelProposesPlaces(t *testing.T) {
	p := begin(t)
	f := p.folder()
	m := newModel(t, func(q string) string {
		out := []map[string]any{}
		for _, x := range regexp.MustCompile(`File (\d+): (\S.*)`).FindAllStringSubmatch(q, -1) {
			to := "Pictures/" + filepath.Base(x[2])
			switch {
			case strings.HasSuffix(x[2], "notes from the phone call.txt"):
				to = "../../outside.txt"
			case strings.HasSuffix(x[2], "price list.csv"):
				to = "Prices/price list.exe"
			}
			out = append(out, map[string]any{"n": json.Number(x[1]), "to": to, "why": "<b>picture</b>"})
		}
		out = append(out, map[string]any{"n": 999, "to": "x.txt"})
		b, _ := json.Marshal(map[string]any{"places": out})
		return string(b)
	})
	p.own(m)
	b := p.ok("/job", append([]string{"folder", f, "do", "plan"}, sortInvoices...)...)
	plan := strings.TrimPrefix(at(b), "/plan/")
	before := p.files()
	b = p.ok("/ask", "plan", plan, "kind", "places", "contents", "1")
	has(t, b, "Inbox/IMG_2291.jpg", "Rosa wants the long tables")
	b = p.ok("/ask", "plan", plan, "kind", "places")
	hasNot(t, b, "Rosa wants")
	code, b := p.send(b)
	if code != 200 || at(b) != "/plan/"+plan+"?show=ask" {
		t.Fatal(code, at(b), plainText(b))
	}
	has(t, b, "Each one needs your yes", "answers were not used", "Pictures/")
	v, _ := p.s.plan(plan)
	some := 0
	for _, c := range v.Plan.Changes {
		if c.By == "model" {
			some++
			if c.On || c.Doubt == "" || strings.Contains(c.To, "outside") || strings.HasSuffix(c.To, ".exe") {
				t.Errorf("%+v", c)
			}
		}
	}
	if some < 2 || !same(before, p.files()) {
		t.Fatal(some)
	}
	// a file that is crossed out does not go along
	b = p.ok("/ask", "plan", plan, "kind", "places")
	if code, _ := p.post(at(b), "do", "send", "model", "own:near", "part", "0"); code != 422 {
		t.Fatal(code)
	}
}

func TestModelFindsValues(t *testing.T) {
	p := begin(t)
	f := p.folder()
	m := newModel(t, func(q string) string {
		n := regexp.MustCompile(`Text (\d+)\. Look for:[^\n]*\n[^\x00]*?318\.20`).FindStringSubmatch(q)
		k := "0"
		if n != nil {
			all := regexp.MustCompile(`Text (\d+)\.`).FindAllStringSubmatchIndex(q[:strings.Index(q, "318.20")], -1)
			l := all[len(all)-1]
			k = q[l[2]:l[3]]
		}
		return `{"values":[{"n":` + k + `,"name":"Total","value":"318.20","quote":"Please pay 318.20 euros"},{"n":` + k + `,"name":"Total","value":"999","quote":"Please pay 318.20 euros"},{"n":` + k + `,"name":"Date","value":"2026-01-01","quote":"not in the file"}]}`
	})
	p.own(m)
	b := p.ok("/job", "folder", f, "do", "plan", "kind", "collect", "title", "Totals", "only", "Inbox/scan0048.txt", "mode", "fields", "fname", "No", "fafter", "Invoice", "fkind", "word", "fname", "Total", "fafter", "Total due", "fkind", "amount", "out", "Totals.xlsx")
	plan := strings.TrimPrefix(at(b), "/plan/")
	has(t, p.get("/plan/"+plan+"?show=table"), "missing")
	code, b := p.send(p.ok("/ask", "plan", plan, "kind", "values"))
	if code != 200 {
		t.Fatal(code, plainText(b))
	}
	has(t, b, "The model found 1 values", "2 answers were not used", "318.2")
	hasNot(t, b, "999")
}

func TestModelTroubleAndStop(t *testing.T) {
	p := begin(t)
	f := p.folder()
	m := newModel(t, func(string) string { return "" })
	p.own(m)
	_, b := p.send(p.ok("/ask", "folder", f, "kind", "job", "wish", "x"))
	has(t, b, "The model returned an empty answer")
	m.mu.Lock()
	m.hold = make(chan struct{})
	m.mu.Unlock()
	b = p.ok("/ask", "folder", f, "kind", "job", "wish", "x")
	q := strings.TrimPrefix(at(b), "/ask/")
	form := url.Values{"token": {p.s.token}, "model": {"own:near"}, "do": {"send"}}
	_, b = p.raw("POST", p.url("/ask/"+q), form, map[string]string{"Origin": "http://" + p.s.Host})
	for m.n.Load() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	p.post(at(b) + "/stop")
	_, b = p.raw("GET", p.url("/ask/"+q), nil, nil)
	has(t, b, "Stopped.")
	if m.n.Load() != 2 {
		t.Fatal(m.n.Load())
	}
	// the program ends while a question is out: it is not sent again
	b = p.ok("/ask", "folder", f, "kind", "job", "wish", "y")
	q = strings.TrimPrefix(at(b), "/ask/")
	x, _ := p.s.question(q)
	x.State, x.Model = "out", "own:near"
	if err := p.s.keep(x); err != nil {
		t.Fatal(err)
	}
	p.stop()
	n := open(t, p.home, p.dir)
	n.s.late()
	has(t, n.get("/ask/"+q), "not sent a second time")
	if m.n.Load() != 2 {
		t.Fatal(m.n.Load())
	}
}

func TestLetter(t *testing.T) {
	p := begin(t)
	f := p.folder()
	m := newModel(t, func(string) string { return "Dear {{Name}},\nwe look forward to {{Event}}.\n" })
	p.own(m)
	b := p.ok("/ask", "folder", f, "kind", "letter", "table", "Customers.csv", "wish", "A friendly reminder")
	has(t, b, "Name Company Street")
	hasNot(t, b, "Lindqvist")
	code, b := p.send(b)
	if code != 200 || !strings.HasPrefix(at(b), "/plan/") {
		t.Fatal(code, plainText(b))
	}
	has(t, p.get(at(b)+"/new/1"), "we look forward to {{Event}}")
	plan := at(b)
	p.ok(plan+"/mark", "n", "1", "on", "1", "to", "Reminder.txt")
	p.ok(plan + "/run")
	if _, err := os.Stat(filepath.Join(p.dir, "Reminder.txt")); err != nil {
		t.Fatal(err)
	}
	b = p.ok("/job", "folder", f, "do", "plan", "kind", "fill", "title", "Reminders", "template", "Reminder.txt", "table", "Customers.csv", "out", "Letters/{Name}")
	has(t, b, "Rosa Lindqvist.txt")
}

// team is a small stand-in for the server.
type team struct {
	*httptest.Server
	mu       sync.Mutex
	set      link.Settings
	revoked  bool
	asked    int
	fetched  int
	stopped  int
	report   string
	answer   string
	breaking bool
}

func newTeam(t *testing.T) *team {
	x := &team{set: link.Settings{Team: "Marlow", Person: "Elena", Alone: true, Models: []link.Offer{{Name: "team-model", Window: 32000, Most: 4000}}}}
	m := http.NewServeMux()
	stream := func(w http.ResponseWriter, s string) {
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": s}, "finish_reason": "stop"}}})
		_, _ = fmt.Fprintf(w, "event: onionskin\ndata: {\"cost\":12,\"left\":88}\n\ndata: %s\n\ndata: [DONE]\n\n", b)
	}
	on := func(p string, h func(http.ResponseWriter, *http.Request)) {
		m.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			x.mu.Lock()
			defer x.mu.Unlock()
			if x.revoked && !strings.HasSuffix(p, "begin") {
				http.Error(w, `{"error":"unknown"}`, 401)
				return
			}
			h(w, r)
		})
	}
	on("POST /api/v1/device/begin", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"code":"ABCD-EFGH","ticket":"t1","every":1,"for":60}`)
	})
	on("POST /api/v1/device/poll", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"status":"yes","key":"os_secretkey","device":"Desk","team":"Marlow","person":"Elena"}`)
	})
	on("GET /api/v1/device/settings", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(x.set) })
	on("POST /api/v1/device/bye", func(w http.ResponseWriter, _ *http.Request) { x.revoked = true; _, _ = fmt.Fprint(w, "{}") })
	on("POST /api/v1/device/report", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		x.report = string(b)
		_, _ = fmt.Fprint(w, `{"url":"http://server/r/1"}`)
	})
	on("POST /api/v1/device/ask", func(w http.ResponseWriter, _ *http.Request) {
		x.asked++
		if x.breaking {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\"}}]}\n\n")
			return
		}
		stream(w, x.answer)
	})
	on("GET /api/v1/device/ask/{id}", func(w http.ResponseWriter, _ *http.Request) { x.fetched++; stream(w, x.answer) })
	on("POST /api/v1/device/ask/{id}/stop", func(w http.ResponseWriter, _ *http.Request) { x.stopped++; _, _ = fmt.Fprint(w, "{}") })
	x.Server = httptest.NewServer(m)
	t.Cleanup(x.Close)
	return x
}

func (p *person) connect(x *team) {
	p.t.Helper()
	has(p.t, p.ok("/team/connect", "url", x.URL, "name", "Desk"), "ABCD-EFGH")
	for range 200 {
		if b := p.get("/team"); strings.Contains(b, "What the team can see") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.t.Fatal("not connected")
}

func TestTeam(t *testing.T) {
	p := begin(t)
	f := p.folder()
	x := newTeam(t)
	j := job.Job{Kind: "overview", Title: "Look around", Overview: &job.Overview{}}
	x.set.Rules = []tree.Rule{{Match: "Contracts/**", Say: "never", Note: "Contracts stay as they are"}, {Match: "", Say: "never"}, {Match: "x", Say: "allow"}}
	x.set.Recipes = []link.Recipe{{ID: 7, Version: 2, Job: j}, {ID: 8, Version: 1, Job: job.Job{Kind: "shell"}}}
	x.answer = `{"kind":"overview","title":"From the team","overview":{}}`
	p.connect(x)
	b := p.get("/folder/" + f)
	has(t, b, "Look around", "team, version 2", "Contracts stay as they are")
	b = p.ok("/job", "folder", f, "from", "team:7", "do", "plan")
	hasNot(t, b, "Rental agreement")
	// a break in the middle: the answer is fetched, the question is not repeated
	x.mu.Lock()
	x.breaking = true
	x.mu.Unlock()
	b = p.ok("/ask", "folder", f, "kind", "job", "wish", "x")
	_, b = p.post(at(b), "model", "team:team-model", "do", "send", "part", "0")
	has(t, b, "From the team")
	if x.asked != 1 || x.fetched != 1 {
		t.Fatal(x.asked, x.fetched)
	}
	// names only
	x.mu.Lock()
	x.set.Names, x.set.Alone = true, false
	x.mu.Unlock()
	p.ok("/team/refresh")
	b = p.ok("/job", "folder", f, "do", "plan", "kind", "collect", "title", "Totals", "only", "Inbox/*", "mode", "fields", "fname", "Total", "fafter", "Total due", "fkind", "amount", "out", "Totals.xlsx")
	if code, b := p.post("/ask", "plan", strings.TrimPrefix(at(b), "/plan/"), "kind", "values"); code != 422 {
		t.Fatal(code, plainText(b))
	}
	b = p.ok("/job", append([]string{"folder", f, "do", "plan"}, sortInvoices...)...)
	plan := at(b)
	hasNot(t, p.ok("/ask", "plan", strings.TrimPrefix(plan, "/plan/"), "kind", "places", "contents", "1"), "Rosa wants")
	b = p.ok("/job", append([]string{"folder", f, "do", "time", "hours", "1", "alone", "1"}, sortInvoices...)...)
	has(t, b, "waits for your yes", "nothing happens by itself")
	// a report shows only what the person has seen
	b = p.ok(plan + "/run")
	run := at(b)
	has(t, p.ok(run+"/share", "text", "Done"), "This is what the server gets", "No names of files")
	if x.report != "" {
		t.Fatal("sent too early")
	}
	p.ok(run+"/share", "text", "Done", "sure", "1")
	if strings.Contains(x.report, "scan0041") || !strings.Contains(x.report, "Done") {
		t.Fatal(x.report)
	}
	p.ok(run+"/share", "names", "1", "sure", "1")
	if !strings.Contains(x.report, "scan0041") {
		t.Fatal(x.report)
	}
	// revoked: the rules hold, models and recipes are gone, the rest works
	x.mu.Lock()
	x.revoked = true
	x.mu.Unlock()
	p.ok("/team/refresh")
	b = p.get("/folder/" + f)
	has(t, b, "Contracts stay as they are")
	hasNot(t, b, "Look around")
	hasNot(t, p.ok("/job", "folder", f, "do", "plan", "kind", "overview", "title", "o"), "Rental agreement")
	p.stop()
	n := open(t, p.home, p.dir)
	has(t, n.get("/folder/"+f), "Contracts stay as they are") // before the server was asked
	n.ok("/team/leave")
	hasNot(t, n.get("/folder/"+f), "Contracts stay as they are")
	if b, err := os.ReadFile(filepath.Join(p.home, "config.json")); err != nil || strings.Contains(string(b), "os_secretkey") {
		t.Fatal(err)
	}
}

func TestLateAnswer(t *testing.T) {
	p := begin(t)
	f := p.folder()
	x := newTeam(t)
	x.answer = `{"kind":"overview","title":"Arrived later","overview":{}}`
	p.connect(x)
	b := p.ok("/ask", "folder", f, "kind", "job", "wish", "x")
	id := strings.TrimPrefix(at(b), "/ask/")
	q, _ := p.s.question(id)
	q.State, q.Model, q.Team = "out", "team:team-model", true
	if err := p.s.keep(q); err != nil {
		t.Fatal(err)
	}
	p.stop()
	n := open(t, p.home, p.dir)
	n.s.refresh()
	n.s.late()
	b = n.get("/ask/" + id)
	has(t, b, "Open it")
	if x.asked != 0 || x.fetched != 1 {
		t.Fatal(x.asked, x.fetched)
	}
}

func TestCrashOffersBoth(t *testing.T) {
	p := begin(t)
	for i := range 300 { // steps go in groups, so there must be enough of them to stop in the middle
		if err := os.WriteFile(filepath.Join(p.dir, "Inbox", fmt.Sprintf("more %d.txt", i)), []byte(fmt.Sprintf("Invoice\nInvoice no: M-%d\n", i)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f := p.folder()
	b := p.ok("/job", append([]string{"folder", f, "do", "plan"}, sortInvoices...)...)
	before := p.files()
	v, _ := p.s.plan(strings.TrimPrefix(at(b), "/plan/"))
	w, err := p.s.store.Start(t.Context(), v, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	w.Hook = func(_ string, i int) error {
		if i >= 3 {
			cancel()
		}
		return nil
	}
	_ = w.Do(ctx)
	w.Close()
	p.stop()
	n := open(t, p.home, p.dir)
	has(t, n.get("/"), "stopped halfway")
	b = n.get("/run/" + w.ID)
	has(t, b, "Go on", "Take it all back")
	n.ok("/run/" + w.ID + "/on")
	has(t, n.get("/run/"+w.ID), "done")
	n.ok("/run/" + w.ID + "/back")
	if !same(before, n.files()) {
		t.Fatal("not restored")
	}
}

func TestInside(t *testing.T) {
	st := value.Style{}
	for _, c := range []struct {
		quote, val, kind string
		want             bool
	}{
		{"Please pay 318.20 euros", "318.20", "amount", true}, {"Total 1.234,50 EUR", "1234.50", "amount", true}, {"Total 1 234,50", "1234.5", "amount", true},
		{"Total 318.20", "18.20", "amount", false}, {"Total 318.20", "31820", "amount", false}, {"of 9 April 2026", "2026-04-09", "date", true},
		{"of 9 April 2026", "2026-04-08", "date", false}, {"from Harbour  Glassworks", "harbour glassworks", "text", true}, {"from Harbour", "Harwick", "text", false},
	} {
		if got := inside(c.quote, c.val, c.kind, st); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
