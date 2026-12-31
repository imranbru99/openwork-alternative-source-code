package pdf

import (
	"math"
	"strconv"
	"strings"
)

// Upright returns the words that run from left to right, which are those that can be read in lines.
func (p *Page) Upright() []Word {
	out := []Word{}
	for _, w := range p.Words {
		if math.Abs(w.angle) < .1 {
			out = append(out, w)
		}
	}
	return out
}

func ff(x float64) string {
	return strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(x, 'f', 2, 64), "0"), ".")
}
