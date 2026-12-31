package pdf

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Word is a run of characters without a space. X and Y are the top left corner
// of its box; all numbers are points (1/72 inch) from the top left of the page.
type Word struct {
	T string  `json:"t"`
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
	S float64 `json:"s"` // font size
	B bool    `json:"b,omitempty"`

	base, angle  float64
	family, fill string
	italic, hide bool
}

// Base is the height of the baseline.
func (w Word) Base() float64 { return w.base }

// shape is a drawn line or area in page space.
type shape struct {
	d, fill, stroke string
	width           float64
	even            bool
}

// Picture is an image on a page.
type Picture struct {
	Data []byte
	Type string // image/jpeg or image/png
	m    matrix
	W, H int
}

// Page is one page with everything that was understood.
type Page struct {
	W, H     float64
	Words    []Word
	Pictures []Picture
	// Unread is set when the page shows letters without a readable character map
	// or a picture in a format that is not supported.
	Unread bool
	order  []any // shapes, words and picture numbers in drawing order
}

type matrix [6]float64

func (m matrix) mul(n matrix) matrix {
	return matrix{m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3], m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3], m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5]}
}

func (m matrix) at(x, y float64) (float64, float64) {
	return x*m[0] + y*m[2] + m[4], x*m[1] + y*m[3] + m[5]
}

type gstate struct {
	ctm                        matrix
	fill, stroke               string
	lw                         float64
	font                       *font
	size, tc, tw, tz, tl, rise float64
	mode                       int
}

type reader struct {
	f        *file
	p        *Page
	fonts    map[any]*font
	steps    int
	deadline time.Time
	images   int
}

const maxSteps = 1500000

// Read returns at most limit pages and the number of pages in the file.
func Read(b []byte, limit int) (pages []Page, total int, err error) {
	defer func() {
		if v := recover(); v != nil {
			pages, total, err = nil, 0, ErrDamaged
		}
	}()
	f, err := open(b)
	if err != nil {
		return nil, 0, err
	}
	r := &reader{f: f, fonts: map[any]*font{}, deadline: time.Now().Add(20 * time.Second)}
	leaves, seen := []dict{}, map[ref]bool{}
	var walk func(v any, up dict, depth int)
	walk = func(v any, up dict, depth int) {
		if x, ok := v.(ref); ok {
			if seen[x] {
				return
			}
			seen[x] = true
		}
		d := f.dict(v)
		if d == nil || depth > maxDepth || len(leaves) >= 5000 {
			return
		}
		own := dict{}
		for _, k := range []name{"Resources", "MediaBox", "CropBox", "Rotate"} {
			if own[k] = up[k]; d[k] != nil {
				own[k] = d[k]
			}
		}
		if kids := f.arr(d["Kids"]); kids != nil && d["Type"] != name("Page") {
			for _, k := range kids {
				walk(k, own, depth+1)
			}
			return
		}
		own["Contents"] = d["Contents"]
		leaves = append(leaves, own)
	}
	walk(f.root["Pages"], dict{}, 0)
	if len(leaves) == 0 {
		return nil, 0, ErrDamaged
	}
	for i, d := range leaves {
		if i >= limit {
			break
		}
		pages = append(pages, r.page(d))
	}
	return pages, len(leaves), nil
}

func (r *reader) page(d dict) Page {
	box := r.f.nums(d["CropBox"])
	if len(box) != 4 {
		box = r.f.nums(d["MediaBox"])
	}
	if len(box) != 4 || math.Abs(box[2]-box[0]) < 10 || math.Abs(box[3]-box[1]) < 10 || math.Abs(box[2]-box[0]) > 20000 || math.Abs(box[3]-box[1]) > 20000 {
		box = []float64{0, 0, 612, 792}
	}
	x0, y0, x1, y1 := min(box[0], box[2]), min(box[1], box[3]), max(box[0], box[2]), max(box[1], box[3])
	w, h := x1-x0, y1-y0
	p := &Page{W: w, H: h}
	m := matrix{1, 0, 0, -1, -x0, y1}
	switch ((r.f.int(d["Rotate"])%360 + 360) % 360) / 90 {
	case 1:
		m, p.W, p.H = matrix{0, 1, 1, 0, -y0, -x0}, h, w
	case 2:
		m = matrix{-1, 0, 0, 1, x1, -y0}
	case 3:
		m, p.W, p.H = matrix{0, -1, -1, 0, y1, x1}, h, w
	}
	r.p = p
	body := []byte{}
	switch c := r.f.get(d["Contents"]).(type) {
	case *stream:
		body = r.f.decode(c)
	case array:
		for _, x := range c {
			if s, ok := r.f.get(x).(*stream); ok {
				body = append(append(body, r.f.decode(s)...), '\n')
			}
		}
	}
	r.run(body, r.f.dict(d["Resources"]), gstate{ctm: m, fill: "#000", stroke: "#000", lw: 1, tz: 1}, 0)
	p.finish()
	return *p
}

func hexColor(v []float64) string {
	c := func(x float64) byte { return byte(math.Round(min(1, max(0, x)) * 255)) }
	var r, g, b byte
	switch len(v) {
	case 1:
		r = c(v[0])
		g, b = r, r
	case 3:
		r, g, b = c(v[0]), c(v[1]), c(v[2])
	case 4:
		k := 1 - v[3]
		r, g, b = c((1-v[0])*k), c((1-v[1])*k), c((1-v[2])*k)
	default:
		return "#000"
	}
	const h = "0123456789abcdef"
	return string([]byte{'#', h[r>>4], h[r&15], h[g>>4], h[g&15], h[b>>4], h[b&15]})
}

func (r *reader) run(body []byte, res dict, g gstate, depth int) {
	if depth > 12 {
		return
	}
	l, stack, saved := &lexer{b: body}, []any{}, []gstate{}
	var tm, lm matrix
	path := strings.Builder{}
	cx, cy := 0.0, 0.0
	n := func(i int) float64 { // i counts from the end
		if i = len(stack) - i; i >= 0 {
			v, _ := stack[i].(float64)
			return v
		}
		return 0
	}
	nums := func() []float64 {
		out := []float64{}
		for _, v := range stack {
			if x, ok := v.(float64); ok {
				out = append(out, x)
			}
		}
		return out
	}
	pt := func(c string, xy ...float64) {
		if path.Len() > 400000 {
			return
		}
		path.WriteString(c)
		for i := 0; i+1 < len(xy); i += 2 {
			x, y := g.ctm.at(xy[i], xy[i+1])
			path.WriteString(ff(x) + " " + ff(y) + " ")
		}
	}
	draw := func(fill, stroke, even bool) {
		if path.Len() > 0 && len(r.p.order) < 60000 {
			s := shape{d: path.String(), even: even, width: g.lw * math.Sqrt(math.Abs(g.ctm[0]*g.ctm[3]-g.ctm[1]*g.ctm[2]))}
			if fill {
				s.fill = g.fill
			}
			if stroke {
				s.stroke = g.stroke
			}
			r.p.order = append(r.p.order, s)
		}
		path.Reset()
	}
	show := func(s string) {
		if g.font == nil {
			return
		}
		r.show(&g, &tm, s)
	}
	for {
		if r.steps++; r.steps > maxSteps || r.steps%4096 == 0 && time.Now().After(r.deadline) {
			return
		}
		v, err := l.next(0, false)
		if err != nil {
			return
		}
		op, isCmd := v.(cmd)
		if !isCmd {
			if len(stack) < 4000 {
				stack = append(stack, v)
			}
			continue
		}
		switch op {
		case "q":
			if len(saved) < 500 {
				saved = append(saved, g)
			}
		case "Q":
			if k := len(saved); k > 0 {
				g, saved = saved[k-1], saved[:k-1]
			}
		case "cm":
			g.ctm = matrix{n(6), n(5), n(4), n(3), n(2), n(1)}.mul(g.ctm)
		case "w":
			g.lw = n(1)
		case "BT":
			tm = matrix{1, 0, 0, 1, 0, 0}
			lm = tm
		case "Tf":
			g.size = n(1)
			if len(stack) >= 2 {
				if k, ok := stack[len(stack)-2].(name); ok {
					g.font = r.font(r.f.dict(res["Font"])[k])
				}
			}
		case "Tc":
			g.tc = n(1)
		case "Tw":
			g.tw = n(1)
		case "Tz":
			g.tz = n(1) / 100
		case "TL":
			g.tl = n(1)
		case "Ts":
			g.rise = n(1)
		case "Tr":
			g.mode = int(n(1))
		case "Td", "TD":
			if op == "TD" {
				g.tl = -n(1)
			}
			lm = matrix{1, 0, 0, 1, n(2), n(1)}.mul(lm)
			tm = lm
		case "Tm":
			lm = matrix{n(6), n(5), n(4), n(3), n(2), n(1)}
			tm = lm
		case "T*", "'", "\"":
			if op == "\"" {
				g.tw, g.tc = n(3), n(2)
			}
			lm = matrix{1, 0, 0, 1, 0, -g.tl}.mul(lm)
			tm = lm
			if op != "T*" && len(stack) > 0 {
				s, _ := stack[len(stack)-1].(str)
				show(string(s))
			}
		case "Tj":
			if len(stack) > 0 {
				s, _ := stack[len(stack)-1].(str)
				show(string(s))
			}
		case "TJ":
			if len(stack) > 0 {
				a, _ := stack[len(stack)-1].(array)
				for _, x := range a {
					switch v := x.(type) {
					case str:
						show(string(v))
					case float64:
						tm = matrix{1, 0, 0, 1, -v / 1000 * g.size * g.tz, 0}.mul(tm)
					}
				}
			}
		case "g", "rg", "k", "sc", "scn":
			if v := nums(); len(v) > 0 {
				g.fill = hexColor(v)
			} else {
				g.fill = "#d8d8d8" // a pattern
			}
		case "G", "RG", "K", "SC", "SCN":
			if v := nums(); len(v) > 0 {
				g.stroke = hexColor(v)
			}
		case "cs":
			g.fill = "#000"
		case "CS":
			g.stroke = "#000"
		case "m":
			cx, cy = n(2), n(1)
			pt("M", cx, cy)
		case "l":
			cx, cy = n(2), n(1)
			pt("L", cx, cy)
		case "c":
			pt("C", n(6), n(5), n(4), n(3), n(2), n(1))
			cx, cy = n(2), n(1)
		case "v":
			pt("C", cx, cy, n(4), n(3), n(2), n(1))
			cx, cy = n(2), n(1)
		case "y":
			pt("C", n(4), n(3), n(2), n(1), n(2), n(1))
			cx, cy = n(2), n(1)
		case "h":
			pt("Z")
		case "re":
			x, y, w, h := n(4), n(3), n(2), n(1)
			pt("M", x, y)
			pt("L", x+w, y, x+w, y+h, x, y+h)
			pt("Z")
		case "S":
			draw(false, true, false)
		case "s":
			pt("Z")
			draw(false, true, false)
		case "f", "F":
			draw(true, false, false)
		case "f*":
			draw(true, false, true)
		case "B":
			draw(true, true, false)
		case "B*":
			draw(true, true, true)
		case "b", "b*":
			pt("Z")
			draw(true, true, op == "b*")
		case "n":
			path.Reset()
		case "Do":
			if len(stack) == 0 {
				break
			}
			k, _ := stack[len(stack)-1].(name)
			x, ok := r.f.get(r.f.dict(res["XObject"])[k]).(*stream)
			if !ok {
				break
			}
			switch r.f.get(x.dict["Subtype"]) {
			case name("Image"):
				r.picture(x, g.ctm)
			case name("Form"):
				in := g
				if m := r.f.nums(x.dict["Matrix"]); len(m) == 6 {
					in.ctm = matrix(m).mul(g.ctm)
				}
				inner := r.f.dict(x.dict["Resources"])
				if inner == nil {
					inner = res
				}
				r.run(r.f.decode(x), inner, in, depth+1)
			}
		case "BI": // a picture inside the page text: skip to its end
			i := bytes.Index(body[l.p:], []byte("ID"))
			if i < 0 {
				return
			}
			l.p += i + 2
			for {
				j := bytes.Index(body[l.p:], []byte("EI"))
				if j < 0 {
					return
				}
				l.p += j + 2
				if isSpace(body[l.p-3]) && (l.p == len(body) || isSpace(body[l.p])) {
					break
				}
			}
		}
		stack = stack[:0]
	}
}

func (r *reader) font(v any) *font {
	k := any(nil)
	if x, ok := v.(ref); ok {
		k = x
		if ft := r.fonts[k]; ft != nil {
			return ft
		}
	}
	if r.f.dict(v) == nil {
		return nil
	}
	ft := r.f.font(v)
	if k != nil {
		r.fonts[k] = ft
	}
	return ft
}

// show adds the characters of one string and moves the text position.
func (r *reader) show(g *gstate, tm *matrix, s string) {
	var w Word
	flush := func() {
		if w.T != "" && len(r.p.Words) < 60000 {
			r.p.Words = append(r.p.Words, w)
			r.p.order = append(r.p.order, len(r.p.Words)-1)
		}
		w = Word{}
	}
	for _, c := range g.font.decode(s) {
		if r.steps++; r.steps > maxSteps {
			break
		}
		m := matrix{g.size * g.tz, 0, 0, g.size, 0, g.rise}.mul(*tm).mul(g.ctm)
		size := math.Hypot(m[2], m[3])
		adv := c.width*g.size + g.tc
		if c.space {
			adv += g.tw
		}
		x0, y0 := m[4], m[5]
		x1, y1 := m.at(c.width, 0)
		*tm = matrix{1, 0, 0, 1, adv * g.tz, 0}.mul(*tm)
		if !g.font.known {
			if c.text = ""; c.width > 0 {
				r.p.Unread = true
			}
		}
		t := strings.Map(func(x rune) rune {
			if x < 32 || x == '\u00ad' || x == '\ufeff' || x == '\ufffd' {
				return -1
			}
			return x
		}, c.text)
		if strings.TrimFunc(t, unicode.IsSpace) == "" || x0 < -50 || y0 < -50 || x0 > r.p.W+50 || y0 > r.p.H+50 || size < .5 {
			flush()
			continue
		}
		if w.T == "" {
			w = Word{X: x0, base: y0, S: size, B: g.font.bold, italic: g.font.italic, family: g.font.family, fill: g.fill, hide: g.mode == 3, angle: math.Atan2(m[1], m[0])}
			if g.mode == 1 || g.mode == 5 {
				w.fill = g.stroke
			}
		}
		w.T += ligatures.Replace(t)
		w.W = math.Hypot(x1-w.X, y1-w.base)
	}
	flush()
}

var ligatures = strings.NewReplacer("ﬁ", "fi", "ﬂ", "fl", "ﬀ", "ff", "ﬃ", "ffi", "ﬄ", "ffl", "\u2212", "-", "\u2010", "-", "\u2011", "-")

// finish joins pieces of words, which many programs draw one by one to adjust the spacing.
func (p *Page) finish() {
	out, moved := []Word{}, map[int]int{}
	for i, w := range p.Words {
		if n := len(out); n > 0 {
			l := &out[n-1]
			gap := w.X - (l.X + l.W)
			if l.angle == 0 && w.angle == 0 && math.Abs(l.base-w.base) < l.S*.1 && math.Abs(l.S-w.S) < .5 && gap > -l.S*.25 && gap < l.S*.13 && l.fill == w.fill && l.B == w.B && i > 0 {
				l.T, l.W = l.T+w.T, w.X+w.W-l.X
				moved[i] = -1
				continue
			}
		}
		moved[i] = len(out)
		out = append(out, w)
	}
	order := p.order[:0]
	for _, o := range p.order {
		if i, ok := o.(int); ok {
			if moved[i] < 0 {
				continue
			}
			o = moved[i]
		}
		order = append(order, o)
	}
	p.Words, p.order = out, order
	for i := range p.Words {
		w := &p.Words[i]
		w.Y, w.H = w.base-w.S*.8, w.S*1.06
	}
}

func (r *reader) picture(x *stream, m matrix) {
	d := x.dict
	w, h := r.f.int(d["Width"]), r.f.int(d["Height"])
	if r.f.get(d["ImageMask"]) == true || w < 2 || h < 2 {
		return
	}
	// tiny on the page or too many: decoration
	if math.Abs(m[0])+math.Abs(m[1]) < 4 || r.images > 40 || w*h > 80<<20 {
		return
	}
	r.images++
	b, left := r.f.decodeUntil(x)
	pic := Picture{m: m, W: w, H: h}
	switch left {
	case "DCTDecode", "DCT":
		pic.Data, pic.Type = b, "image/jpeg"
	case "":
		if pic.Data = r.png(d, b, w, h); pic.Data == nil {
			r.p.Unread = true
			return
		}
		pic.Type = "image/png"
	default:
		r.p.Unread = true
		return
	}
	r.p.Pictures = append(r.p.Pictures, pic)
	r.p.order = append(r.p.order, pictureNo(len(r.p.Pictures)-1))
}

type pictureNo int

func (r *reader) png(d dict, b []byte, w, h int) []byte {
	bits, comps := r.f.int(d["BitsPerComponent"]), 0
	var table []byte
	base := 3
	space := r.f.get(d["ColorSpace"])
	if a, ok := space.(array); ok && len(a) > 0 {
		k, _ := r.f.get(a[0]).(name)
		switch k {
		case "ICCBased":
			comps = 3
			if s := r.f.dict(a[min(1, len(a)-1)]); s != nil {
				comps = r.f.int(s["N"])
			}
		case "Indexed", "I":
			if len(a) < 4 {
				return nil
			}
			comps = 1
			switch t := r.f.get(a[3]).(type) {
			case str:
				table = []byte(t)
			case *stream:
				table = r.f.decode(t)
			}
			if n := r.f.int(a[2]) + 1; n > 0 {
				base = len(table) / n
			}
		case "CalRGB":
			comps = 3
		case "CalGray":
			comps = 1
		}
	} else {
		switch space {
		case name("DeviceRGB"), name("RGB"):
			comps = 3
		case name("DeviceGray"), name("G"):
			comps = 1
		case name("DeviceCMYK"), name("CMYK"):
			comps = 4
		}
	}
	if comps != 1 && comps != 3 && comps != 4 || bits != 8 && comps != 1 || !slices.Contains([]int{1, 2, 4, 8}, bits) {
		return nil
	}
	row := (w*comps*bits + 7) / 8
	if len(b) < row*h {
		b = append(b, make([]byte, min(row*h-len(b), maxStream))...)
	}
	if len(b) < row*h {
		return nil
	}
	flip := false
	if dec := r.f.nums(d["Decode"]); len(dec) >= 2 && dec[0] > dec[1] {
		flip = true
	}
	var alpha []byte
	if s, ok := r.f.get(d["SMask"]).(*stream); ok && r.f.int(s.dict["Width"]) == w && r.f.int(s.dict["Height"]) == h && r.f.int(s.dict["BitsPerComponent"]) == 8 {
		if a, left := r.f.decodeUntil(s); left == "" && len(a) >= w*h {
			alpha = a
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		line := b[y*row:]
		for x := range w {
			c := color.NRGBA{A: 255}
			switch comps {
			case 1:
				v := int(line[x*bits/8]) >> (8 - bits - x*bits%8) & (1<<bits - 1)
				if table != nil {
					if i := v * base; base > 0 && i+base <= len(table) {
						if base >= 3 {
							c.R, c.G, c.B = table[i], table[i+1], table[i+2]
						} else {
							c.R, c.G, c.B = table[i], table[i], table[i]
						}
					}
				} else {
					v = v * 255 / (1<<bits - 1)
					if flip {
						v = 255 - v
					}
					c.R, c.G, c.B = byte(v), byte(v), byte(v)
				}
			case 3:
				c.R, c.G, c.B = line[x*3], line[x*3+1], line[x*3+2]
			case 4:
				k := 255 - int(line[x*4+3])
				c.R, c.G, c.B = byte((255-int(line[x*4]))*k/255), byte((255-int(line[x*4+1]))*k/255), byte((255-int(line[x*4+2]))*k/255)
			}
			if alpha != nil {
				c.A = alpha[y*w+x]
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}
