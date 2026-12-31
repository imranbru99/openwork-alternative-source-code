package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	_ "image/jpeg" // size of embedded photos
	"strings"
)

// The fonts of the writer. Every PDF viewer brings them, so nothing is embedded.
const (
	Sans     = "F1"
	SansBold = "F2"
	Mono     = "F3"
	MonoBold = "F4"
	Serif    = "F5"
)

var written = [][2]string{{Sans, "Helvetica"}, {SansBold, "Helvetica-Bold"}, {Mono, "Courier"}, {MonoBold, "Courier-Bold"}, {Serif, "Times-Roman"}}

// Doc is a PDF file in the making.
type Doc struct {
	Title string
	pages []*Sheet
}

// Sheet is a page to draw on. Positions are points from the top left corner.
type Sheet struct {
	W, H float64
	b    bytes.Buffer
	pics [][]byte
}

// Add starts a new page.
func (d *Doc) Add(w, h float64) *Sheet {
	s := &Sheet{W: w, H: h}
	d.pages = append(d.pages, s)
	return s
}

// Color is a mix of red, green and blue from 0 to 1.
type Color [3]float64

func (c Color) op(o string) string { return fmt.Sprintf("%.3g %.3g %.3g %s\n", c[0], c[1], c[2], o) }

// Width measures text.
func Width(font string, size float64, s string) float64 {
	if font == Mono || font == MonoBold {
		return float64(len(ansi(s))) * .6 * size
	}
	t := map[string]map[int]float64{Sans: helv, SansBold: helvB, Serif: times}[font]
	w := 0.0
	for _, c := range []byte(ansi(s)) {
		if x, ok := t[int(c)]; ok {
			w += x
		} else {
			w += 556
		}
	}
	return w * size / 1000
}

// ansi converts text to the Windows encoding. Characters without a place in it become a question mark.
func ansi(s string) string {
	out := []byte{}
	for _, r := range s {
		switch {
		case r < 128 || r >= 0xa0 && r < 256:
			out = append(out, byte(r))
		default:
			c := byte('?')
			for i, h := range winHigh {
				if h == r {
					c = byte(0x80 + i)
					break
				}
			}
			out = append(out, c)
		}
	}
	return string(out)
}

var escape = strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)", "\r", "", "\n", " ")

// Text writes one line; y is the baseline.
func (s *Sheet) Text(x, y float64, font string, size float64, c Color, t string) {
	fmt.Fprintf(&s.b, "%sBT /%s %.5g Tf %.5g %.5g Td (%s) Tj ET\n", c.op("rg"), font, size, x, s.H-y, escape.Replace(ansi(t)))
}

// Right writes one line that ends at x.
func (s *Sheet) Right(x, y float64, font string, size float64, c Color, t string) {
	s.Text(x-Width(font, size, t), y, font, size, c, t)
}

// Box fills a rectangle.
func (s *Sheet) Box(x, y, w, h float64, c Color) {
	fmt.Fprintf(&s.b, "%s%.5g %.5g %.5g %.5g re f\n", c.op("rg"), x, s.H-y-h, w, h)
}

// Line draws a straight line.
func (s *Sheet) Line(x1, y1, x2, y2, width float64, c Color) {
	fmt.Fprintf(&s.b, "%s%.3g w %.5g %.5g m %.5g %.5g l S\n", c.op("RG"), width, x1, s.H-y1, x2, s.H-y2)
}

// JPEG places a photo.
func (s *Sheet) JPEG(b []byte, x, y, w, h float64) {
	s.pics = append(s.pics, b)
	fmt.Fprintf(&s.b, "q %.5g 0 0 %.5g %.5g %.5g cm /P%d Do Q\n", w, h, x, s.H-y-h, len(s.pics))
}

// Bytes returns the finished file.
func (d *Doc) Bytes() []byte {
	var b bytes.Buffer
	offs := []int{0}
	obj := func(s string) int {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs)-1, s)
		return len(offs) - 1
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	fonts := ""
	for _, f := range written {
		fonts += fmt.Sprintf("/%s %d 0 R ", f[0], obj("<</Type/Font/Subtype/Type1/Encoding/WinAnsiEncoding/BaseFont/"+f[1]+">>"))
	}
	kids, first := []string{}, len(offs)
	count := 0
	for _, p := range d.pages {
		count += 2 + len(p.pics)
	}
	tree := first + count
	for _, p := range d.pages {
		pics := ""
		for i, j := range p.pics {
			c, _, err := image.DecodeConfig(bytes.NewReader(j))
			if err != nil {
				c = image.Config{Width: 1, Height: 1}
			}
			pics += fmt.Sprintf("/P%d %d 0 R ", i+1, obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/DCTDecode/Length %d>>\nstream\n%s\nendstream", c.Width, c.Height, len(j), j)))
		}
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		_, _ = w.Write(p.b.Bytes())
		_ = w.Close()
		body := obj(fmt.Sprintf("<</Filter/FlateDecode/Length %d>>\nstream\n%s\nendstream", z.Len(), z.Bytes()))
		n := obj(fmt.Sprintf("<</Type/Page/Parent %d 0 R/MediaBox[0 0 %.5g %.5g]/Resources<</Font<<%s>>/XObject<<%s>>>>/Contents %d 0 R>>", tree, p.W, p.H, fonts, pics, body))
		kids = append(kids, fmt.Sprintf("%d 0 R", n))
	}
	obj(fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", len(kids), strings.Join(kids, " ")))
	root := obj(fmt.Sprintf("<</Type/Catalog/Pages %d 0 R>>", tree))
	info := obj("<</Title(" + escape.Replace(ansi(d.Title)) + ")>>")
	at := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs))
	for _, o := range offs[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root %d 0 R/Info %d 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offs), root, info, at)
	return b.Bytes()
}
