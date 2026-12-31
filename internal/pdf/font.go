package pdf

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// glyph is one shown character.
type glyph struct {
	text  string
	width float64 // in text space, 1 is the font size
	space bool    // the single byte 32, which takes word spacing
}

type font struct {
	family string // sans, serif or mono
	bold   bool
	italic bool
	wide   bool // two bytes per character
	scale  float64
	chars  [256]string
	widths map[int]float64
	miss   float64
	cmap   *cmap
	known  bool // the letters of this font can be read
}

// winHigh holds the characters 0x80 to 0x9f of the Windows encoding.
var winHigh = []rune("€•‚ƒ„…†‡ˆ‰Š‹Œ•Ž••‘’“”•–—˜™š›œ•žŸ")

var macHigh = []rune("ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø¿¡¬√ƒ≈∆«»…\u00a0ÀÃÕŒœ–—“”‘’÷◊ÿŸ⁄€‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔ\uf8ffÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ")

var stdHigh = map[int]rune{0x27: '’', 0x60: '‘', 0xa1: '¡', 0xa2: '¢', 0xa3: '£', 0xa4: '⁄', 0xa5: '¥', 0xa6: 'ƒ', 0xa7: '§', 0xa8: '¤', 0xa9: '\'', 0xaa: '“', 0xab: '«', 0xac: '‹', 0xad: '›', 0xae: 'ﬁ', 0xaf: 'ﬂ', 0xb1: '–', 0xb2: '†', 0xb3: '‡', 0xb4: '·', 0xb6: '¶', 0xb7: '•', 0xb8: '‚', 0xb9: '„', 0xba: '”', 0xbb: '»', 0xbc: '…', 0xbd: '‰', 0xbf: '¿', 0xd0: '—', 0xe1: 'Æ', 0xe3: 'ª', 0xe8: 'Ł', 0xe9: 'Ø', 0xea: 'Œ', 0xeb: 'º', 0xf1: 'æ', 0xf5: 'ı', 0xf8: 'ł', 0xf9: 'ø', 0xfa: 'œ', 0xfb: 'ß'}

var glyphNames = func() map[string]rune {
	m := map[string]rune{}
	ascii := strings.Fields("space exclam quotedbl numbersign dollar percent ampersand quotesingle parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven eight nine colon semicolon less equal greater question at")
	for i, n := range ascii {
		m[n] = rune(32 + i)
	}
	for c := 'A'; c <= 'Z'; c++ {
		m[string(c)], m[string(c+32)] = c, c+32
	}
	for i, n := range strings.Fields("bracketleft backslash bracketright asciicircum underscore grave") {
		m[n] = rune(91 + i)
	}
	for i, n := range strings.Fields("braceleft bar braceright asciitilde") {
		m[n] = rune(123 + i)
	}
	latin := strings.Fields("exclamdown cent sterling currency yen brokenbar section dieresis copyright ordfeminine guillemotleft logicalnot softhyphen registered macron degree plusminus twosuperior threesuperior acute mu paragraph periodcentered cedilla onesuperior ordmasculine guillemotright onequarter onehalf threequarters questiondown Agrave Aacute Acircumflex Atilde Adieresis Aring AE Ccedilla Egrave Eacute Ecircumflex Edieresis Igrave Iacute Icircumflex Idieresis Eth Ntilde Ograve Oacute Ocircumflex Otilde Odieresis multiply Oslash Ugrave Uacute Ucircumflex Udieresis Yacute Thorn germandbls agrave aacute acircumflex atilde adieresis aring ae ccedilla egrave eacute ecircumflex edieresis igrave iacute icircumflex idieresis eth ntilde ograve oacute ocircumflex otilde odieresis divide oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis")
	for i, n := range latin {
		m[n] = rune(0xa1 + i)
	}
	for n, r := range map[string]rune{"quoteright": '’', "quoteleft": '‘', "quotedblleft": '“', "quotedblright": '”', "quotesinglbase": '‚', "quotedblbase": '„', "endash": '–', "emdash": '—', "bullet": '•', "ellipsis": '…', "Euro": '€', "euro": '€', "fi": 'ﬁ', "fl": 'ﬂ', "trademark": '™', "dagger": '†', "daggerdbl": '‡', "perthousand": '‰', "Scaron": 'Š', "scaron": 'š', "Zcaron": 'Ž', "zcaron": 'ž', "OE": 'Œ', "oe": 'œ', "Ydieresis": 'Ÿ', "florin": 'ƒ', "minus": '−', "nbspace": '\u00a0', "Lslash": 'Ł', "lslash": 'ł', "dotlessi": 'ı', "fraction": '⁄', "guilsinglleft": '‹', "guilsinglright": '›', "nonbreakingspace": '\u00a0', "circumflex": 'ˆ', "tilde": '˜'} {
		m[n] = r
	}
	return m
}()

func glyphRune(n string) string {
	if r, ok := glyphNames[n]; ok {
		return string(r)
	}
	base, _, cut := strings.Cut(n, ".")
	if cut {
		if r, ok := glyphNames[base]; ok {
			return string(r)
		}
	}
	for _, p := range []string{"uni", "u"} {
		if h, ok := strings.CutPrefix(base, p); ok && len(h) >= 4 && len(h) <= 6 {
			if v, err := strconv.ParseUint(h, 16, 32); err == nil {
				return string(rune(v))
			}
		}
	}
	return ""
}

// widths of the standard fonts for the characters 32 to 126, in thousandths
var (
	helv  = afm("278 278 355 556 556 889 667 191 333 333 389 584 278 333 278 278 556 556 556 556 556 556 556 556 556 556 278 278 584 584 584 556 1015 667 667 722 722 667 611 778 722 278 500 667 556 833 722 778 667 778 722 667 611 722 667 944 667 667 611 278 278 278 469 556 333 556 556 500 556 556 278 556 556 222 222 500 222 833 556 556 556 556 333 500 278 556 500 722 500 500 500 334 260 334 584")
	helvB = afm("278 333 474 556 556 889 722 238 333 333 389 584 278 333 278 278 556 556 556 556 556 556 556 556 556 556 333 333 584 584 584 611 975 722 722 722 722 667 611 778 722 278 556 722 611 833 722 778 667 778 722 667 611 722 667 944 667 667 611 333 278 333 584 556 333 556 611 556 611 556 333 611 611 278 278 556 278 889 611 611 611 611 389 556 333 611 556 778 556 556 500 389 280 389 584")
	times = afm("250 333 408 500 500 833 778 180 333 333 500 564 250 333 250 278 500 500 500 500 500 500 500 500 500 500 278 278 564 564 564 444 921 722 667 667 722 611 556 722 722 333 389 722 611 889 722 722 556 722 667 556 611 722 722 944 722 722 611 333 278 333 469 500 333 444 500 444 500 444 333 500 500 278 278 500 278 778 500 500 500 500 333 389 278 500 500 722 500 500 444 480 200 480 541")
)

func afm(s string) map[int]float64 {
	m := map[int]float64{}
	for i, w := range strings.Fields(s) {
		n, _ := strconv.ParseFloat(w, 64)
		m[32+i] = n
	}
	return m
}

func (f *file) font(v any) *font {
	d := f.dict(v)
	ft := &font{family: "sans", scale: .001, widths: map[int]float64{}, miss: 500, known: true}
	base, _ := f.get(d["BaseFont"]).(name)
	desc := f.dict(d["FontDescriptor"])
	sub, _ := f.get(d["Subtype"]).(name)
	if s, ok := f.get(d["ToUnicode"]).(*stream); ok {
		ft.cmap = readCmap(f.decode(s))
	}
	if sub == "Type0" {
		ft.wide = true
		ds := f.arr(d["DescendantFonts"])
		if len(ds) > 0 {
			c := f.dict(ds[0])
			desc = f.dict(c["FontDescriptor"])
			ft.miss = 1000
			if v, ok := f.get(c["DW"]).(float64); ok {
				ft.miss = v
			}
			w := f.arr(c["W"])
			for i := 0; i+1 < len(w); {
				a := f.int(w[i])
				if list, ok := f.get(w[i+1]).(array); ok {
					for j, x := range list {
						ft.widths[a+j] = f.num(x)
					}
					i += 2
				} else if i+2 < len(w) {
					b, x := f.int(w[i+1]), f.num(w[i+2])
					for k := a; k <= b && k-a < 70000; k++ {
						ft.widths[k] = x
					}
					i += 3
				} else {
					break
				}
			}
		}
		if ft.cmap == nil {
			if s, ok := f.get(d["Encoding"]).(*stream); ok {
				ft.cmap = readCmap(f.decode(s))
			}
			ft.known = ft.cmap != nil && len(ft.cmap.m) > 0
		}
	} else {
		f.simple(ft, d, sub, base, desc)
	}
	n, flags := strings.ToLower(string(base)), f.int(desc["Flags"])
	ft.bold = strings.Contains(n, "bold") || strings.Contains(n, "black") || strings.Contains(n, "semi") || f.num(desc["FontWeight"]) >= 600
	ft.italic = strings.Contains(n, "italic") || strings.Contains(n, "oblique")
	switch {
	case strings.Contains(n, "courier") || strings.Contains(n, "mono") || strings.Contains(n, "consol") || flags&1 != 0:
		ft.family = "mono"
	case strings.Contains(n, "times") || strings.Contains(n, "serif") && !strings.Contains(n, "sans") || strings.Contains(n, "georgia") || strings.Contains(n, "garamond") || flags&2 != 0 && !strings.Contains(n, "sans"):
		ft.family = "serif"
	}
	return ft
}

func (f *file) simple(ft *font, d dict, sub, base name, desc dict) {
	enc, diffs := name(""), array{}
	switch e := f.get(d["Encoding"]).(type) {
	case name:
		enc = e
	case dict:
		enc, _ = f.get(e["BaseEncoding"]).(name)
		diffs = f.arr(e["Differences"])
	}
	for i := 32; i < 256; i++ {
		switch {
		case enc == "MacRomanEncoding" && i >= 128 && i-128 < len(macHigh):
			ft.chars[i] = string(macHigh[i-128])
		case enc != "WinAnsiEncoding" && enc != "MacRomanEncoding" && (i > 126 || i == 0x27 || i == 0x60) && stdHigh[i] != 0:
			ft.chars[i] = string(stdHigh[i])
		case i >= 0x80 && i < 0xa0:
			ft.chars[i] = string(winHigh[i-0x80])
		case i != 127:
			ft.chars[i] = string(rune(i))
		}
	}
	at, named, unread := 0, 0, 0
	for _, x := range diffs {
		switch v := f.get(x).(type) {
		case float64:
			at = int(v)
		case name:
			if at >= 0 && at < 256 {
				ft.chars[at] = glyphRune(string(v))
				named++
				if ft.chars[at] == "" {
					unread++
				}
			}
			at++
		}
	}
	// a subset font whose glyphs only have made-up names cannot be read without a character map
	ft.known = ft.cmap != nil || named == 0 || unread*2 <= named
	if sub == "Type3" {
		if m := f.nums(d["FontMatrix"]); len(m) == 6 && m[0] != 0 {
			ft.scale = m[0]
		}
		ft.miss = 0
	}
	if v, ok := f.get(desc["MissingWidth"]).(float64); ok {
		ft.miss = v
	}
	first := f.int(d["FirstChar"])
	ws := f.arr(d["Widths"])
	for i, w := range ws {
		ft.widths[first+i] = f.num(w)
	}
	if len(ws) == 0 {
		n := strings.ToLower(string(base))
		switch {
		case strings.Contains(n, "courier"):
			ft.miss = 600
		case strings.Contains(n, "times"):
			ft.widths = times
		case strings.Contains(n, "bold"):
			ft.widths, ft.miss = helvB, 556
		default:
			ft.widths, ft.miss = helv, 556
		}
	}
}

func (ft *font) decode(s string) []glyph {
	out := make([]glyph, 0, len(s))
	for i := 0; i < len(s); {
		n, code := 1, int(s[i])
		if ft.wide {
			n = 2
			if ft.cmap != nil && ft.cmap.one {
				n = 1
			}
			if n == 2 && i+1 < len(s) {
				code = code<<8 | int(s[i+1])
			}
		}
		g := glyph{width: ft.miss * ft.scale, space: n == 1 && code == 32}
		if w, ok := ft.widths[code]; ok {
			g.width = w * ft.scale
		}
		if t, ok := ft.cmap.get(code); ok {
			g.text = t
		} else if !ft.wide {
			g.text = ft.chars[code&255]
		} else if ft.cmap != nil {
			g.text = ""
		}
		out = append(out, g)
		i += n
	}
	return out
}

// cmap translates character codes to text.
type cmap struct {
	m   map[int]string
	one bool // codes are a single byte
}

func (c *cmap) get(code int) (string, bool) {
	if c == nil {
		return "", false
	}
	t, ok := c.m[code]
	return t, ok
}

func readCmap(b []byte) *cmap {
	c, l, stack := &cmap{m: map[int]string{}}, &lexer{b: b}, []any{}
	code := func(v any) int {
		s, _ := v.(str)
		n := 0
		for i := 0; i < len(s) && i < 4; i++ {
			n = n<<8 | int(s[i])
		}
		return n
	}
	for len(c.m) < 200000 {
		v, err := l.next(0, false)
		if err != nil {
			break
		}
		op, isCmd := v.(cmd)
		if !isCmd {
			if len(stack) < 100000 {
				stack = append(stack, v)
			}
			continue
		}
		switch op {
		case "endcodespacerange":
			for i := 0; i < len(stack); i++ {
				if s, ok := stack[i].(str); ok {
					c.one = len(s) == 1
				}
			}
		case "endbfchar":
			for i := 0; i+1 < len(stack); i += 2 {
				c.m[code(stack[i])] = utf16be(stack[i+1])
			}
		case "endbfrange":
			for i := 0; i+2 < len(stack); i += 3 {
				a, z := code(stack[i]), code(stack[i+1])
				if list, ok := stack[i+2].(array); ok {
					for j, x := range list {
						c.m[a+j] = utf16be(x)
					}
					continue
				}
				r := []rune(utf16be(stack[i+2]))
				if len(r) == 0 {
					continue
				}
				for k := a; k <= z && k-a < 65536; k++ {
					c.m[k] = string(r)
					r[len(r)-1]++
				}
			}
		}
		stack = stack[:0]
	}
	return c
}

func utf16be(v any) string {
	s, _ := v.(str)
	if len(s) == 1 {
		return string(rune(s[0]))
	}
	u := []uint16{}
	for i := 0; i+1 < len(s); i += 2 {
		u = append(u, uint16(s[i])<<8|uint16(s[i+1]))
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}
