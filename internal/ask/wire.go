// Package ask puts questions to language models and reads their answers.
package ask

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Message is one message in the form most model services understand.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Usage is what a request took.
type Usage struct {
	In    int64 `json:"prompt_tokens"`
	Out   int64 `json:"completion_tokens"`
	Micro int64 `json:"-"` // millionths of a dollar, 0 if unknown
	Left  int64 `json:"-"` // what the person has left this month, -1 if there is no ceiling
}

// Request is one question to a model.
type Request struct {
	ID       string // the same question has the same number, also when it is asked for again
	Messages []Message
	Most     int // tokens of the answer
}

// Reply is an answer. When an error comes with it, Text holds what had arrived.
type Reply struct {
	Text  string
	Usage Usage
	Cut   bool // the answer reached the largest length
}

// Info describes a model.
type Info struct {
	Name   string // as the person knows it
	From   string // whose connection it is
	Window int    // tokens that fit
	Most   int    // tokens of an answer
}

// Model answers questions.
type Model interface {
	Info() Info
	Ask(ctx context.Context, q Request) (Reply, error)
}

// Trouble is a problem whose text can be shown. It never repeats what a service has answered.
type Trouble struct {
	Text  string
	Lost  bool // the question may have been answered and paid for, but the answer did not arrive
	Cause error
}

func (t *Trouble) Error() string { return t.Text }

// Unwrap gives access to the cause.
func (t *Trouble) Unwrap() error { return t.Cause }

// ErrStopped is the cause when the person stopped an answer.
var ErrStopped = errors.New("stopped")

const mostAnswer = 400 << 10

// ReadStream reads an answer as server-sent events, or as one JSON object from
// services that do not stream. note gets events with a name of their own.
func ReadStream(r io.Reader, contentType string, emit func(string), note func(event, data string)) (Reply, error) {
	var out Reply
	var text strings.Builder
	type delta struct{ Content string }
	var part struct {
		Choices []struct {
			Delta, Message delta
			Finish         string `json:"finish_reason"`
		}
		Usage *Usage
		Error any
	}
	size := 0
	finish := ""
	take := func(d delta) error {
		if d.Content != "" {
			if size += len(d.Content); size > mostAnswer {
				return &Trouble{Text: "the answer is longer than this program accepts"}
			}
			text.WriteString(d.Content)
			emit(d.Content)
		}
		return nil
	}
	end := func(err error) (Reply, error) {
		out.Text = text.String()
		if err != nil {
			return out, err
		}
		out.Cut = finish == "length"
		if out.Text == "" && !out.Cut {
			return out, &Trouble{Text: "the model returned an empty answer"}
		}
		return out, nil
	}
	if !strings.Contains(contentType, "event-stream") {
		b, err := io.ReadAll(io.LimitReader(r, 8<<20))
		if err != nil {
			return end(broken(err))
		}
		if json.Unmarshal(b, &part) != nil || len(part.Choices) == 0 {
			return end(&Trouble{Text: "the model returned an unreadable answer"})
		}
		finish = part.Choices[0].Finish
		if part.Usage != nil {
			out.Usage = *part.Usage
		}
		return end(take(part.Choices[0].Message))
	}
	sc := bufio.NewScanner(io.LimitReader(r, 32<<20))
	sc.Buffer(nil, 4<<20)
	event := ""
	for sc.Scan() {
		l := sc.Text()
		if l == "" {
			event = ""
			continue
		}
		if e, ok := strings.CutPrefix(l, "event:"); ok {
			event = strings.TrimSpace(e)
			continue
		}
		d, ok := strings.CutPrefix(l, "data:")
		if !ok {
			continue
		}
		d = strings.TrimSpace(d)
		if event != "" && event != "message" {
			note(event, d)
			continue
		}
		if d == "[DONE]" {
			if finish == "" {
				finish = "stop"
			}
			break
		}
		part.Choices, part.Usage, part.Error = nil, nil, nil
		if json.Unmarshal([]byte(d), &part) != nil {
			continue
		}
		if part.Error != nil {
			return end(&Trouble{Text: "the model service reported a problem in the middle of the answer"})
		}
		if part.Usage != nil && part.Usage.In+part.Usage.Out > 0 {
			m, left := out.Usage.Micro, out.Usage.Left
			out.Usage = *part.Usage
			out.Usage.Micro, out.Usage.Left = m, left
		}
		if len(part.Choices) > 0 {
			if part.Choices[0].Finish != "" {
				finish = part.Choices[0].Finish
			}
			if err := take(part.Choices[0].Delta); err != nil {
				return end(err)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return end(broken(err))
	}
	if finish == "" {
		return end(broken(io.ErrUnexpectedEOF))
	}
	return end(nil)
}

func broken(err error) error {
	if errors.Is(err, context.Canceled) {
		return &Trouble{Text: "stopped", Cause: ErrStopped}
	}
	return &Trouble{Text: "the connection broke in the middle of the answer", Lost: true, Cause: err}
}

// Direct is a connection from this computer to a service with the common form of requests.
type Direct struct {
	Name, Base, Key, Model string
	Window                 int
	In, Out                float64 // dollars for a million tokens
	Wait                   time.Duration
}

// Info describes the model.
func (d *Direct) Info() Info {
	w := d.Window
	if w <= 0 {
		w = 128000
	}
	return Info{Name: d.Name, From: "your own key", Window: w, Most: min(8192, w/4)}
}

// Check reports why this connection cannot be used.
func (d *Direct) Check() error {
	u, err := url.Parse(d.Base)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return &Trouble{Text: "the address of the model " + d.Name + " must begin with https:// or http://"}
	}
	if u.Scheme == "http" && d.Key != "" && !near(u.Hostname()) {
		return &Trouble{Text: "the address of the model " + d.Name + " is not encrypted, so the key would travel in the open; use https://"}
	}
	return nil
}

func near(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}

// Ask sends one question. It never sends it a second time.
func (d *Direct) Ask(ctx context.Context, q Request) (Reply, error) {
	if err := d.Check(); err != nil {
		return Reply{}, err
	}
	body := map[string]any{"model": d.Model, "messages": q.Messages, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	if q.Most > 0 {
		body["max_tokens"] = q.Most
	}
	b, err := json.Marshal(body)
	if err != nil {
		return Reply{}, err
	}
	rq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(d.Base, "/")+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return Reply{}, &Trouble{Text: "the address of the model cannot be used", Cause: err}
	}
	rq.Header.Set("Content-Type", "application/json")
	rq.Header.Set("Accept", "text/event-stream")
	if d.Key != "" {
		rq.Header.Set("Authorization", "Bearer "+d.Key)
	}
	rs, err := Client(d.Wait).Do(rq)
	if err != nil {
		return Reply{}, Unreachable("the model service", err)
	}
	defer func() { _ = rs.Body.Close() }()
	if rs.StatusCode != http.StatusOK {
		return Reply{}, Refused(rs.StatusCode)
	}
	out, err := ReadStream(rs.Body, rs.Header.Get("Content-Type"), func(string) {}, func(string, string) {})
	if ctx.Err() != nil && err != nil {
		err = &Trouble{Text: "stopped", Cause: ErrStopped}
	}
	out.Usage.Micro = int64(float64(out.Usage.In)*d.In + float64(out.Usage.Out)*d.Out)
	out.Usage.Left = -1
	return out, err
}

// Client does not follow redirects, because the whole question would be sent again to another address.
func Client(wait time.Duration) *http.Client {
	if wait <= 0 {
		wait = 5 * time.Minute
	}
	return &http.Client{Timeout: wait, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 15 * time.Second}).DialContext, TLSHandshakeTimeout: 15 * time.Second, ForceAttemptHTTP2: true, DisableKeepAlives: true}}
}

// Unreachable describes a request without an answer.
func Unreachable(who string, err error) error {
	var ne net.Error
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return &Trouble{Text: "stopped", Cause: ErrStopped}
	case errors.As(err, &op) && op.Op == "dial":
		return &Trouble{Text: who + " could not be reached", Cause: err}
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		return &Trouble{Text: who + " did not answer in time", Lost: true, Cause: err}
	}
	return &Trouble{Text: "the connection to " + who + " broke", Lost: true, Cause: err}
}

// Refused describes an answer that is not a success.
func Refused(status int) error {
	t := fmt.Sprintf("the model service answered with %d", status)
	switch {
	case status == 401 || status == 403:
		t += ": it refused the key"
	case status == 404:
		t += ": check the address and the name of the model"
	case status == 413 || status == 400:
		t += ": it did not accept the question, perhaps because it is too long"
	case status == 429:
		t += ": too many requests, or no credit left"
	case status >= 300 && status < 400:
		t += ": it wants to send the question to another address, which this program does not do"
	}
	return &Trouble{Text: t}
}

// Tokens is a guess that is rather too high.
func Tokens(s string) int { return len(s)/3 + 1 }
