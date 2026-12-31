// Package value reads amounts and dates as people write them, exactly and
// without guessing: what can be read in two ways is reported as such.
package value

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Style says how the files of a folder write numbers and dates.
type Style struct {
	Decimal string // "." or ",", empty when it differs
	Order   string // "day" or "month" comes first, empty when it differs
}

// Dec is an exact decimal number.
type Dec struct {
	n     *big.Int
	scale int
}

// Zero is 0.
func Zero() Dec { return Dec{big.NewInt(0), 0} }

// Add returns the exact sum.
func (d Dec) Add(e Dec) Dec {
	s := max(d.scale, e.scale)
	return Dec{new(big.Int).Add(d.at(s), e.at(s)), s}
}

func (d Dec) at(scale int) *big.Int {
	n := new(big.Int)
	if d.n != nil {
		n.Set(d.n)
	}
	return n.Mul(n, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale-d.scale)), nil))
}

// Cmp compares two numbers.
func (d Dec) Cmp(e Dec) int { s := max(d.scale, e.scale); return d.at(s).Cmp(e.at(s)) }

// Places is the number of digits after the point.
func (d Dec) Places() int { return d.scale }

// String writes the number with a point and without grouping.
func (d Dec) String() string {
	if d.n == nil {
		return "0"
	}
	s := new(big.Int).Abs(d.n).String()
	if d.scale > 0 {
		if len(s) <= d.scale {
			s = strings.Repeat("0", d.scale-len(s)+1) + s
		}
		s = s[:len(s)-d.scale] + "." + s[len(s)-d.scale:]
	}
	if d.n.Sign() < 0 {
		s = "-" + s
	}
	return s
}

// Amount is a number as it was written.
type Amount struct {
	Dec
	Unit  string // EUR, USD, % or empty
	Doubt string // why it can be read in two ways
}

var signs = map[string]string{"€": "EUR", "£": "GBP", "$": "USD", "¥": "JPY", "₹": "INR", "৳": "BDT", "%": "%"}

var codes = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range strings.Fields("USD EUR GBP BDT INR AUD CAD NZD CHF SEK NOK DKK PLN CZK HUF RON TRY AED SAR QAR SGD MYR HKD CNY JPY KRW THB IDR PHP VND PKR LKR NPR ZAR KES NGN GHS EGP BRL MXN ARS CLP COP ILS") {
		m[c] = true
	}
	return m
}()

var digits = regexp.MustCompile(`^(?:\d[\d.,' ]*|[.,]\d+)$`)

// ParseAmount reads the whole text as one number, with a currency before or after it.
func ParseAmount(s string, st Style) (Amount, bool) {
	a := Amount{}
	s = strings.TrimSpace(strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\u2009", " ", "\u2212", "-", "’", "'").Replace(s))
	neg := false
	for again := true; again; {
		again = false
		if len(s) > 2 && s[0] == '(' && s[len(s)-1] == ')' && !neg {
			neg, s = true, strings.TrimSpace(s[1:len(s)-1])
		}
		for k, u := range signs {
			for _, cut := range []func(string, string) (string, bool){strings.CutPrefix, strings.CutSuffix} {
				if r, ok := cut(s, k); ok && a.Unit == "" {
					a.Unit, s, again = u, strings.TrimSpace(r), true
				}
			}
		}
		if len(s) > 3 && a.Unit == "" {
			if h := s[:3]; codes[h] {
				a.Unit, s, again = h, strings.TrimSpace(s[3:]), true
			} else if t := s[len(s)-3:]; codes[t] {
				a.Unit, s, again = t, strings.TrimSpace(s[:len(s)-3]), true
			}
		}
		if s != "" && (s[0] == '-' || s[0] == '+') {
			neg, s, again = neg != (s[0] == '-'), strings.TrimSpace(s[1:]), true
		} else if r, ok := strings.CutSuffix(s, "-"); ok && r != "" {
			neg, s, again = !neg, strings.TrimSpace(r), true
		}
	}
	if len(s) > 40 || !digits.MatchString(s) {
		return a, false
	}
	dot, comma := strings.LastIndexByte(s, '.'), strings.LastIndexByte(s, ',')
	cut := -1
	switch {
	case dot >= 0 && comma >= 0:
		cut = max(dot, comma)
		if strings.Count(s, s[cut:cut+1]) > 1 {
			return a, false
		}
	case dot >= 0 || comma >= 0:
		i := max(dot, comma)
		sign, tail := s[i:i+1], len(s)-i-1
		lead := strings.TrimLeft(s[:i], "0")
		switch {
		case strings.Count(s, sign) > 1: // 1.234.567
		case strings.ContainsAny(s[:i], "' "), tail != 3, len(lead) > 3, lead == "":
			cut = i
		case st.Decimal == sign:
			cut = i
		case st.Decimal == "":
			a.Doubt = "“" + s + "” can mean " + strings.Replace(s, sign, "", 1) + " or " + strings.Replace(s, sign, ".", 1)
		}
	}
	whole, frac := s, ""
	if cut >= 0 {
		whole, frac = s[:cut], s[cut+1:]
	}
	if strings.ContainsAny(frac, ".,' ") {
		return a, false
	}
	g := strings.FieldsFunc(whole, func(r rune) bool { return strings.ContainsRune(".,' ", r) })
	for i, x := range g { // 1,234,567 or 12,34,567, but not 1.2.3
		if len(g) > 1 && (len(x) > 3 || i > 0 && len(x) < 2 || i == len(g)-1 && len(x) != 3) {
			return a, false
		}
	}
	n, ok := new(big.Int).SetString("0"+strings.Join(g, "")+frac, 10)
	if !ok {
		return a, false
	}
	if neg {
		n.Neg(n)
	}
	a.Dec = Dec{n, len(frac)}
	return a, true
}

// Float turns a number from a spreadsheet, which keeps about 15 digits, into the decimal a person sees there.
func Float(s string) (Dec, bool) {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != f || f > 1e300 || f < -1e300 {
		return Dec{}, false
	}
	t := strconv.FormatFloat(f, 'g', 15, 64)
	m, e, _ := strings.Cut(t, "e")
	x, _ := strconv.Atoi(e)
	neg := strings.HasPrefix(m, "-")
	w, fr, _ := strings.Cut(strings.TrimPrefix(m, "-"), ".")
	fr = strings.TrimRight(fr, "0")
	if x > 0 {
		for len(fr) < x {
			fr += "0"
		}
		w, fr = w+fr[:x], fr[x:]
	} else if x < 0 {
		w = strings.Repeat("0", -x) + w
		w, fr = w[:len(w)+x], w[len(w)+x:]+fr
	}
	n, ok := new(big.Int).SetString("0"+w+fr, 10)
	if !ok {
		return Dec{}, false
	}
	if neg {
		n.Neg(n)
	}
	return Dec{n, len(fr)}, true
}

// Plain reads a number in the form this package writes.
func Plain(s string) (Dec, bool) {
	a, ok := ParseAmount(s, Style{Decimal: "."})
	return a.Dec, ok && !strings.ContainsAny(s, ", '")
}

var months = map[string]int{}

func init() {
	for i, names := range []string{"january jan januar janvier enero", "february feb februar février fevrier febrero", "march mar märz maerz mars marzo mär mrz", "april apr avril abril avr", "may mai mayo", "june jun juni juin junio", "july jul juli juillet julio", "august aug août aout agosto ago", "september sep sept septembre septiembre", "october oct oktober okt octobre octubre", "november nov novembre noviembre", "december dec dezember dez décembre decembre diciembre dic déc"} {
		for _, n := range strings.Fields(names) {
			months[n] = i + 1
		}
	}
}

const tail = `(?:$|[^\d\p{L}])`

var (
	iso    = regexp.MustCompile(`^(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})(?:$|[^\d]|T)`)
	packed = regexp.MustCompile(`^((?:19|20)\d\d)(\d\d)(\d\d)(?:$|[^\d])`)
	number = regexp.MustCompile(`^(\d{1,2})([-/.])[ ]?(\d{1,2})[-/.][ ]?(\d{4}|\d{2})` + tail)
	dayMon = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th|er)?[ .\-/]+(?:de )?(\p{L}{3,10})\.?[ ,\-/]+(?:de )?(\d{4}|\d{2})` + tail)
	monDay = regexp.MustCompile(`^(\p{L}{3,10})\.?[ ]+(\d{1,2})(?:st|nd|rd|th)?[ ,]+(\d{4})` + tail)
)

// Date is a day. Doubt says why it can be read in two ways.
type Date struct {
	time.Time
	Raw   string
	Doubt string
}

// ISO is 2026-12-31.
func (d Date) ISO() string { return d.Format("2006-01-02") }

// DateAt reads a date at the start of a text.
func DateAt(s string, st Style) (Date, bool) {
	if s == "" || s[0] < '0' && s[0] != '\'' || len(s) < 6 {
		return Date{}, false
	}
	y, m, d, doubt, raw := 0, 0, 0, "", ""
	n := func(x string) int { v, _ := strconv.Atoi(x); return v }
	month := func(x string) int { return months[strings.ToLower(x)] }
	cut := func(g []string, last string) string { // without the sign that ended it
		i := strings.LastIndex(g[0], last)
		return g[0][:i+len(last)]
	}
	digit := s[0] >= '0' && s[0] <= '9'
	var g []string
	switch {
	case digit && match(iso, s, &g), digit && match(packed, s, &g):
		y, m, d, raw = n(g[1]), n(g[2]), n(g[3]), cut(g, g[3])
	case digit && match(number, s, &g):
		d, m, y, raw = n(g[1]), n(g[3]), n(g[4]), cut(g, g[4])
		switch {
		case m > 12:
			d, m = m, d
		case d > 12 || d == m || g[2] == ".":
		case st.Order == "month":
			d, m = m, d
		case st.Order == "":
			doubt = "“" + raw + "” can be a day in " + time.Month(m).String() + " or in " + time.Month(d).String()
		}
	case digit && match(dayMon, s, &g):
		d, m, y, raw = n(g[1]), month(g[2]), n(g[3]), cut(g, g[3])
	case !digit && match(monDay, s, &g):
		m, d, y, raw = month(g[1]), n(g[2]), n(g[3]), cut(g, g[3])
	default:
		return Date{}, false
	}
	if i := len(raw); i+1 < len(s) && strings.IndexByte("./-", s[i]) >= 0 && s[i+1] >= '0' && s[i+1] <= '9' {
		return Date{}, false // a piece of a longer number
	}
	if y < 100 {
		y += 2000
		if y > 2069 {
			y -= 100
		}
	}
	if m < 1 || m > 12 || y < 1900 || y > 2200 {
		return Date{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Day() != d {
		return Date{}, false
	}
	return Date{t, raw, doubt}, true
}

func match(re *regexp.Regexp, s string, g *[]string) bool {
	if len(s) > 60 {
		s = strings.ToValidUTF8(s[:60], "")
	}
	*g = re.FindStringSubmatch(s)
	return *g != nil
}

// FindDate returns the first date in a text.
func FindDate(s string, st Style) (Date, bool) {
	prev := ' '
	for i, r := range s {
		if (unicode.IsDigit(r) || unicode.IsLetter(r)) && !unicode.IsDigit(prev) && !(unicode.IsLetter(prev) && unicode.IsLetter(r)) && !(unicode.IsDigit(r) && (prev == '.' || prev == ',') && i > 1 && s[i-2] >= '0' && s[i-2] <= '9') {
			if d, ok := DateAt(s[i:], st); ok {
				return d, true
			}
		}
		prev = r
	}
	return Date{}, false
}

// ParseDate reads the whole text as one date.
func ParseDate(s string, st Style) (Date, bool) {
	s = strings.TrimSpace(s)
	d, ok := DateAt(s, st)
	return d, ok && d.Raw == s
}

// ISOOr is ISO, or nothing for a date that was not found.
func (d Date) ISOOr() string {
	if d.IsZero() {
		return ""
	}
	return d.ISO()
}
