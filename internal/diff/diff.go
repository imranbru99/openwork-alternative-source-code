// Package change compares texts, reads patches and keeps a record of every
// edit, so that each of them can be taken back.
package diff

import (
	"fmt"
	"strconv"
	"strings"
)

// Op is what happens to a line.
type Op byte

// A line stays, goes or comes.
const (
	Same Op = ' '
	Del  Op = '-'
	Add  Op = '+'
)

// Line is one line of a difference. A and B are its numbers before and after, 0 if it has none.
type Line struct {
	Op       Op
	A, B     int
	Text     string
	From, To int // the part of Text that differs from its partner; equal when unknown
}

// Place is a group of lines that belong together.
type Place struct {
	A, AN, B, BN int
	Lines        []Line
}

// Head is the first line of a place as git writes it.
func (p Place) Head() string {
	r := func(at, n int) string {
		if n == 0 {
			at--
		}
		if n == 1 {
			return fmt.Sprint(at)
		}
		return fmt.Sprintf("%d,%d", at, n)
	}
	return "@@ -" + r(p.A, p.AN) + " +" + r(p.B, p.BN) + " @@"
}

// Split cuts a text into lines. The last one keeps the information whether it was ended.
func split(s string) (lines []string, ended bool) {
	if s == "" {
		return nil, true
	}
	ended = strings.HasSuffix(s, "\n")
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n"), ended
}

const noEnd = `\ No newline at end of file`

// Diff compares two texts and returns the places that differ, with some lines around them.
func Diff(a, b string, around int) []Place {
	x, xe := split(a)
	y, ye := split(b)
	// a missing line end is part of the last line, otherwise that difference would be invisible
	if !xe {
		x[len(x)-1] += "\n" + noEnd
	}
	if !ye {
		y[len(y)-1] += "\n" + noEnd
	}
	lines := compare(x, y)
	pair(lines)
	var out []Place
	for i := 0; i < len(lines); {
		if lines[i].Op == Same {
			i++
			continue
		}
		from, to, last := max(0, i-around), i, i
		for to < len(lines) && to-last <= 2*around+1 {
			if lines[to].Op != Same {
				last = to
			}
			to++
		}
		to = min(len(lines), last+around+1)
		p := Place{Lines: lines[from:to]}
		for _, l := range p.Lines {
			if l.Op != Add {
				p.AN++
			}
			if l.Op != Del {
				p.BN++
			}
		}
		p.A, p.B = start(lines[:from], Add)+1, start(lines[:from], Del)+1
		out = append(out, p)
		i = to
	}
	return out
}

func start(ls []Line, not Op) (n int) {
	for _, l := range ls {
		if l.Op != not {
			n++
		}
	}
	return n
}

// compare finds a short way from x to y (Myers), after what is equal at both ends.
func compare(x, y []string) []Line {
	head := 0
	for head < len(x) && head < len(y) && x[head] == y[head] {
		head++
	}
	tail := 0
	for tail < len(x)-head && tail < len(y)-head && x[len(x)-1-tail] == y[len(y)-1-tail] {
		tail++
	}
	out := make([]Line, 0, len(x)+len(y)-head-tail)
	for i := range head {
		out = append(out, Line{Op: Same, A: i + 1, B: i + 1, Text: x[i]})
	}
	a, b := x[head:len(x)-tail], y[head:len(y)-tail]
	i, j := 0, 0
	emit := func(op Op) {
		l := Line{Op: op}
		if op != Add {
			l.A, l.Text = head+i+1, a[i]
			i++
		}
		if op != Del {
			l.B, l.Text = head+j+1, b[j]
			j++
		}
		out = append(out, l)
	}
	for _, op := range script(a, b) {
		emit(op)
	}
	for k := range tail {
		at := len(x) - tail + k
		out = append(out, Line{Op: Same, A: at + 1, B: len(y) - tail + k + 1, Text: x[at]})
	}
	return out
}

const mostSteps = 1500 // a rewrite of a large file is shown as one block

func script(a, b []string) []Op {
	n, m := len(a), len(b)
	all := func() []Op {
		return []Op(strings.Repeat("-", n) + strings.Repeat("+", m))
	}
	if n == 0 || m == 0 {
		return all()
	}
	limit := min(n+m, mostSteps)
	v := make([]int, 2*limit+3)
	var trace [][]int
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int(nil), v[limit-d:limit+d+3]...))
		for k := -d; k <= d; k += 2 {
			at := limit + 1 + k
			var i int
			if k == -d || k != d && v[at-1] < v[at+1] {
				i = v[at+1]
			} else {
				i = v[at-1] + 1
			}
			j := i - k
			for i < n && j < m && a[i] == b[j] {
				i++
				j++
			}
			v[at] = i
			if i >= n && j >= m {
				return back(trace, n, m)
			}
		}
	}
	return all()
}

func back(trace [][]int, i, j int) []Op {
	var rev []Op
	for d := len(trace) - 1; d > 0; d-- {
		v := trace[d] // holds v[limit-d .. limit+d+2]; diagonal k is at d+1+k
		k := i - j
		var from int
		if k == -d || k != d && v[d+k] < v[d+2+k] {
			from = k + 1
		} else {
			from = k - 1
		}
		pi := v[d+1+from]
		pj := pi - from
		for i > pi && j > pj && i-j == k && !(from == k+1 && i == pi || from == k-1 && i == pi+1) {
			rev = append(rev, Same)
			i--
			j--
		}
		if from == k+1 {
			rev = append(rev, Add)
			j--
		} else {
			rev = append(rev, Del)
			i--
		}
	}
	for ; i > 0; i-- {
		rev = append(rev, Same)
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev
}

// pair marks the part that changed inside of a line, where as many lines come as go.
func pair(ls []Line) {
	for i := 0; i < len(ls); {
		if ls[i].Op != Del {
			i++
			continue
		}
		j := i
		for j < len(ls) && ls[j].Op == Del {
			j++
		}
		k := j
		for k < len(ls) && ls[k].Op == Add {
			k++
		}
		if j-i == k-j {
			for n := range j - i {
				mark(&ls[i+n], &ls[j+n])
			}
		}
		i = k
	}
}

func mark(a, b *Line) {
	x, y := []rune(a.Text), []rune(b.Text)
	h := 0
	for h < len(x) && h < len(y) && x[h] == y[h] {
		h++
	}
	t := 0
	for t < len(x)-h && t < len(y)-h && x[len(x)-1-t] == y[len(y)-1-t] {
		t++
	}
	if blank := len(strings.TrimSpace(string(x[:h]))) + len(strings.TrimSpace(string(x[len(x)-t:]))); blank*3 < len(a.Text) {
		return // hardly anything in common
	}
	a.From, a.To = len(string(x[:h])), len(string(x[:len(x)-t]))
	b.From, b.To = len(string(y[:h])), len(string(y[:len(y)-t]))
}

// Count returns how many lines come and go.
func Count(ps []Place) (add, del int) {
	for _, p := range ps {
		for _, l := range p.Lines {
			switch l.Op {
			case Add:
				add++
			case Del:
				del++
			}
		}
	}
	return
}

// Unified writes the difference of one file in the form git reads. An empty
// name on one side means that the file is new or gone.
func Unified(from, to string, a, b string) string {
	name := func(p, side string) string {
		if p == "" {
			return "/dev/null"
		}
		n := side + "/" + p
		if strings.TrimSpace(p) != p || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '"' || r == '\\' }) {
			return strconv.Quote(n) // as git does
		}
		return n
	}
	ps := Diff(a, b, 3)
	if len(ps) == 0 {
		return ""
	}
	var s strings.Builder
	fmt.Fprintf(&s, "--- %s\n+++ %s\n", name(from, "a"), name(to, "b"))
	for _, p := range ps {
		s.WriteString(p.Head() + "\n")
		for _, l := range p.Lines {
			s.WriteByte(byte(l.Op))
			s.WriteString(l.Text)
			s.WriteByte('\n')
		}
	}
	return s.String()
}
