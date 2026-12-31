package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/imranbru99/openwork-alternative-source-code/internal/agent"
	"github.com/imranbru99/openwork-alternative-source-code/internal/ask"
	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
)

const (
	mostQuestion = 5 << 20
	longest      = 5 * time.Minute // of one answer
	atOnce       = 6               // questions of one person that may be out together
)

func relayClient(private bool) *http.Client { return agent.ModelClient(private, longest) }

// flight is a question that is out. It goes on when the computer that asked loses its connection.
type flight struct {
	mu     sync.Mutex
	device int64
	data   []byte
	done   bool
	more   chan struct{} // closed when something was added
	cancel context.CancelCauseFunc
}

func (j *flight) add(b []byte, done bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.data = append(j.data, b...)
	j.done = j.done || done
	close(j.more)
	j.more = make(chan struct{})
}

func (j *flight) from(at int) ([]byte, bool, <-chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.data[at:len(j.data):len(j.data)], j.done, j.more
}

type flights struct {
	mu sync.Mutex
	m  map[int64]*flight // by the number of the record
}

func newFlights() *flights { return &flights{m: map[int64]*flight{}} }

func (js *flights) get(id int64) *flight { js.mu.Lock(); defer js.mu.Unlock(); return js.m[id] }

func (js *flights) stopDevice(id int64) {
	js.mu.Lock()
	defer js.mu.Unlock()
	for _, j := range js.m {
		if j.device == id {
			j.cancel(errStopped)
		}
	}
}

var (
	errStopped = errors.New("stopped by the person")
	goodID     = regexp.MustCompile(`^[A-Za-z0-9_-]{16,80}$`)
)

type question struct {
	Model    string        `json:"model"`
	Messages []ask.Message `json:"messages"`
	Most     int64         `json:"max_tokens"`
}

func (q *question) check() error {
	if len(q.Messages) == 0 || len(q.Messages) > 5000 {
		return userErr("The question cannot be read.")
	}
	for _, m := range q.Messages {
		if m.Role != "system" && m.Role != "user" && m.Role != "assistant" || !utf8.ValidString(m.Content) {
			return userErr("The question cannot be read.")
		}
	}
	return nil
}

// price is in millionths of a dollar, from cents for a million tokens, rounded up.
func price(tokens, cents int64) int64 { return (tokens*cents + 99) / 100 }

func event(name string, v any) []byte {
	b, _ := json.Marshal(v)
	var out bytes.Buffer
	if name != "" {
		out.WriteString("event: " + name + "\n")
	}
	out.WriteString("data: ")
	out.Write(b)
	out.WriteString("\n\n")
	return out.Bytes()
}

func (s *service) relayRoutes() {
	s.device("POST /api/v1/device/ask", "editor", func(c *ctx, d device) error {
		rid := c.R.Header.Get("X-Request-ID")
		if !goodID.MatchString(rid) {
			return userErr("The question has no valid number.")
		}
		var q question
		if err := read(c, mostQuestion, &q); err != nil {
			return err
		}
		if old, err := s.a.DB.One("SELECT * FROM asks WHERE device_id=? AND rid=?", d.id, rid); err != nil {
			return err
		} else if old != nil { // the same question is never paid for twice
			return s.again(c, old)
		}
		if err := q.check(); err != nil {
			return err
		}
		m, err := s.a.DB.One("SELECT m.*, n.url, n.secret FROM models m JOIN connections n ON n.id=m.connection AND n.workspace_id=m.workspace_id WHERE m.workspace_id=? AND m.label=? AND m.state='active' AND n.state='active'", c.WSID(), q.Model)
		if err != nil {
			return err
		}
		if m == nil {
			return userErr("Your team does not offer this model any more. Choose another one.")
		}
		most := m.I("max_out")
		if q.Most > 0 {
			most = min(most, q.Most)
		}
		body := Row{"model": m.S("model"), "messages": q.Messages, "stream": true, "stream_options": Row{"include_usage": true}, "max_tokens": most}
		b, err := json.Marshal(body)
		if err != nil {
			return userErr("The question cannot be read.")
		}
		// a token is at least one byte, so this is never too little
		reserve := price(int64(len(b)), m.I("price_in")) + price(most, m.I("price_out"))
		if err := s.a.Spend(c.WSID(), "requests", 1); err != nil {
			return err
		}
		mon := month(s.now())
		var id int64
		err = s.in(func(tx store) error {
			if tx.Int("SELECT COUNT(*) FROM asks WHERE workspace_id=? AND month=? AND user_id=? AND status='out'", c.WSID(), mon, c.UID()) >= atOnce {
				return userErr("Six of your questions are still being answered. Wait for one of them.")
			}
			if top := ceiling(tx, c.WSID(), c.UID()); top >= 0 {
				if left := top - spent(tx, c.WSID(), c.UID(), mon); reserve > left {
					return userErr("This question could cost up to " + dollars(reserve) + ", and " + dollars(max(0, left)) + " are left of your " + dollars(top) + " for this month. Leave some files out, choose a cheaper model, or ask a manager.")
				}
			}
			var err error
			id, err = tx.Insert("asks", Row{"workspace_id": c.WSID(), "user_id": c.UID(), "device_id": d.id, "rid": rid, "month": mon, "model": m.S("label"), "status": "out", "reserved": reserve, "created_at": s.now().Unix()})
			return err
		})
		if err != nil {
			s.a.Meter(c.WSID(), "requests", -1)
			if old, _ := s.a.DB.One("SELECT * FROM asks WHERE device_id=? AND rid=?", d.id, rid); old != nil {
				return s.again(c, old)
			}
			return err
		}
		run, cancel := context.WithCancelCause(s.bg)
		j := &flight{device: d.id, more: make(chan struct{}), cancel: cancel}
		s.flights.mu.Lock()
		s.flights.m[id] = j
		s.flights.mu.Unlock()
		a := asked{id: id, ws: c.WSID(), uid: c.UID(), month: mon, url: m.S("url"), key: s.a.Open(m.S("secret")), body: b, in: m.I("price_in"), out: m.I("price_out"), reserve: reserve}
		for _, x := range q.Messages {
			a.guess += int64(ask.Tokens(x.Content)) + 4
		}
		go s.run(run, j, a)
		return s.follow(c, j)
	})
	s.device("GET /api/v1/device/ask/{rid}", "editor", func(c *ctx, d device) error {
		r, err := s.a.DB.One("SELECT * FROM asks WHERE device_id=? AND rid=?", d.id, c.R.PathValue("rid"))
		if err != nil {
			return err
		}
		if r == nil {
			return tell(c, 404, "The question did not reach the server. Nothing was asked and nothing was paid for.")
		}
		return s.again(c, r)
	})
	s.device("POST /api/v1/device/ask/{rid}/stop", "viewer", func(c *ctx, d device) error {
		r, err := s.a.DB.One("SELECT id FROM asks WHERE device_id=? AND rid=?", d.id, c.R.PathValue("rid"))
		if err != nil {
			return err
		}
		if j := s.flights.get(r.I("id")); r != nil && j != nil {
			j.cancel(errStopped)
		}
		return c.JSON(200, Row{"ok": true})
	})
}

// follow writes an answer while it grows.
func (s *service) follow(c *ctx, j *flight) error {
	h := c.W.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	c.W.WriteHeader(200)
	fl, _ := c.W.(http.Flusher)
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for at := 0; ; {
		b, done, more := j.from(at)
		if len(b) > 0 {
			if _, err := c.W.Write(b); err != nil {
				return nil
			}
			at += len(b)
		}
		if fl != nil {
			fl.Flush()
		}
		if done {
			return nil
		}
		select {
		case <-more:
		case <-ping.C:
			if _, err := c.W.Write([]byte(": still here\n\n")); err != nil {
				return nil
			}
		case <-c.R.Context().Done():
			return nil
		case <-s.bg.Done(): // the connection must break: an ordinary end would look like a complete answer
			panic(http.ErrAbortHandler)
		}
	}
}

// again gives the answer to a question that was asked before.
func (s *service) again(c *ctx, r Row) error {
	id := r.I("id")
	if j := s.flights.get(id); j != nil {
		end := time.NewTimer(s.linger)
		defer end.Stop()
		for {
			b, done, more := j.from(0)
			if done {
				return send(c, b)
			}
			select {
			case <-more:
				continue
			case <-c.R.Context().Done():
				return nil
			case <-s.bg.Done():
			case <-end.C:
			}
			return c.JSON(http.StatusAccepted, Row{"status": "the answer is still being written"})
		}
	}
	r, err := s.a.DB.One("SELECT status,say,answer FROM asks WHERE id=?", id) // it may have ended since
	if err != nil {
		return err
	}
	if a := s.a.Open(r.S("answer")); r.S("answer") != "" && a != "" {
		return send(c, []byte(a))
	}
	if r.S("status") == "out" {
		return c.JSON(http.StatusAccepted, Row{"status": "the answer is still being written"})
	}
	t := r.S("say")
	if t == "" {
		t = "This answer was kept for ten minutes and is gone. The question was not sent a second time."
	}
	return tell(c, http.StatusGone, t)
}

func send(c *ctx, b []byte) error {
	c.W.Header().Set("Content-Type", "text/event-stream")
	c.W.Header().Set("Cache-Control", "no-store")
	_, _ = c.W.Write(b)
	return nil
}

type asked struct {
	id, ws, uid             int64
	month, url, key         string
	body                    []byte
	in, out, reserve, guess int64
}

// run asks the service once and books what it cost.
func (s *service) run(run context.Context, j *flight, a asked) {
	defer func() {
		if v := recover(); v != nil {
			slog.Error("relay", "value", v)
			j.add(event("problem", Row{"error": "Something went wrong on the server. The error was logged."}), true)
		}
		s.flights.mu.Lock()
		delete(s.flights.m, a.id)
		s.flights.mu.Unlock()
		j.cancel(nil)
	}()
	lim, end := context.WithTimeout(run, longest)
	defer end()
	delta := func(d Row, finish any) []byte {
		return event("", Row{"choices": []Row{{"index": 0, "delta": d, "finish_reason": finish}}})
	}
	var out ask.Reply
	began := false // the service has accepted the question
	err := func() error {
		rq, err := http.NewRequestWithContext(lim, http.MethodPost, a.url+"/chat/completions", bytes.NewReader(a.body))
		if err != nil {
			return &ask.Trouble{Text: "The address of the model service cannot be used. A manager can correct it under Connections."}
		}
		rq.Header.Set("Content-Type", "application/json")
		rq.Header.Set("Accept", "text/event-stream")
		if a.key != "" {
			rq.Header.Set("Authorization", "Bearer "+a.key)
		}
		rs, err := s.client.Do(rq)
		if err != nil {
			return ask.Unreachable("the model service of your team", err)
		}
		defer func() { _ = rs.Body.Close() }()
		if rs.StatusCode != http.StatusOK {
			return ask.Refused(rs.StatusCode)
		}
		began = true
		out, err = ask.ReadStream(rs.Body, rs.Header.Get("Content-Type"), func(t string) { j.add(delta(Row{"content": t}, nil), false) }, func(string, string) {})
		return err
	}()
	if s.bg.Err() != nil {
		return // the server is stopping; the next start books the reserve
	}
	status, say := "done", ""
	var tail []byte
	stopped := errors.Is(context.Cause(run), errStopped)
	switch {
	case err == nil:
		finish := "stop"
		if out.Cut {
			finish = "length"
		}
		tail = append(tail, delta(Row{}, finish)...)
	case stopped:
		status, say = "stopped", "This answer was stopped."
	default:
		status, say = "failed", "The model service could not answer."
		var t *ask.Trouble
		if errors.As(err, &t) {
			say = t.Text
		}
	}
	// what was used, or the best guess if the service did not say
	u, guessed := out.Usage, 0
	u.In, u.Out = max(0, min(u.In, 1e9)), max(0, min(u.Out, 1e9))
	sure := errors.Is(err, context.DeadlineExceeded)
	var t *ask.Trouble
	lost := began || stopped || sure || errors.As(err, &t) && t.Lost
	if u.In+u.Out == 0 && lost {
		guessed = 1
		u.In, u.Out = a.guess, int64(ask.Tokens(out.Text))
	}
	cost := price(u.In, a.in) + price(u.Out, a.out)
	if !lost {
		s.a.Meter(a.ws, "requests", -1) // the service has done nothing
	}
	if say != "" {
		tail = append(tail, event("problem", Row{"error": say})...)
	}
	if u.In+u.Out > 0 && err == nil {
		tail = append(tail, event("", Row{"choices": []Row{}, "usage": Row{"prompt_tokens": u.In, "completion_tokens": u.Out}})...)
	}
	left := int64(-1)
	if top := ceiling(s.a.DB, a.ws, a.uid); top >= 0 {
		left = max(0, top-spent(s.a.DB, a.ws, a.uid, a.month)+a.reserve-cost)
	}
	tail = append(tail, event("onionskin", Row{"cost": cost, "left": left})...)
	if err == nil {
		tail = append(tail, "data: [DONE]\n\n"...)
	}
	all, _, _ := j.from(0)
	kept := s.a.Seal(string(append(append([]byte{}, all...), tail...)))
	if _, e := s.a.DB.Run("UPDATE asks SET status=?, say=?, cost=?, tokens_in=?, tokens_out=?, guessed=?, answer=?, ended_at=? WHERE id=? AND status='out'", status, say, cost, u.In, u.Out, guessed, kept, platform.Now(), a.id); e != nil {
		slog.Error("the cost of a question was not booked", "id", a.id, "err", e)
	}
	j.add(tail, true)
}
