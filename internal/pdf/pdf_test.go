package pdf

import (
	"bytes"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
)

// flat joins the words of a page to lines, in reading order.
func flat(p Page) string {
	b, last := strings.Builder{}, math.Inf(-1)
	for _, w := range p.Words {
		if math.Abs(w.Base()-last) > 3 {
			b.WriteString("\n")
		} else {
			b.WriteString(" ")
		}
		last = w.Base()
		b.WriteString(w.T)
	}
	return b.String()
}

func load(t *testing.T, f string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWriteAndRead(t *testing.T) {
	d := &Doc{Title: "Test (1)"}
	s := d.Add(595, 842)
	s.Text(50, 60, SansBold, 20, Color{}, "Acme (Ltd) \\ £ € é")
	s.Right(500, 100, Mono, 10, Color{1, 0, 0}, "1,234.50")
	s.Box(50, 120, 100, 10, Color{.9, .9, .9})
	s.Line(50, 140, 500, 140, 1, Color{})
	d.Add(300, 300).Text(10, 20, Serif, 9, Color{}, "page two")
	ps, n, err := Read(d.Bytes(), 10)
	if err != nil || n != 2 || len(ps) != 2 {
		t.Fatal(n, err)
	}
	if got := flat(ps[0]); got != "\nAcme (Ltd) \\ £ € é\n1,234.50" {
		t.Errorf("%q", got)
	}
	w := ps[0].Words[len(ps[0].Words)-1]
	if math.Abs(w.X+w.W-500) > .1 || math.Abs(w.Base()-100) > .1 || w.S != 10 || !ps[0].Words[0].B {
		t.Errorf("%+v", w)
	}
}

// Files of other programs: a web browser (embedded fonts, glyph numbers) and Cairo (object streams).
func TestOtherPrograms(t *testing.T) {
	ps, _, err := Read(load(t, "browser.pdf"), 5)
	if err != nil {
		t.Fatal(err)
	}
	got := flat(ps[0])
	for _, want := range []string{"Fjord Office Supplies", "Invoice number: FO-2291", "Copy paper A4, 80 g “white” 12 4.85 58.20", "Total EUR 234.00"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	ps, _, err = Read(load(t, "cairo.pdf"), 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := flat(ps[0]); got != "\nInvoice no. KX-77\nGröße übermäßig 1.250,00 €\nTotal due 99.50" {
		t.Errorf("%q", got)
	}
	ps, _, err = Read(load(t, "scan.pdf"), 5)
	if err != nil || len(ps[0].Words) != 0 || len(ps[0].Pictures) != 1 || ps[0].Pictures[0].Type != "image/jpeg" {
		t.Error("the scan was not found", err, len(ps[0].Pictures))
	}
}

func TestRotated(t *testing.T) {
	d := &Doc{}
	d.Add(200, 100).Text(10, 20, Sans, 10, Color{}, "Hello")
	b := bytes.Replace(d.Bytes(), []byte("/MediaBox"), []byte("/Rotate 90/MediaBox"), 1)
	ps, _, err := Read(b, 1)
	if err != nil || ps[0].W != 100 || ps[0].H != 200 || len(ps[0].Upright()) != 0 || len(ps[0].Words) != 1 {
		t.Errorf("%+v %v", ps, err)
	}
}

func TestLZW(t *testing.T) {
	// the example of the PDF reference
	got := unlzw([]byte{0x80, 0x0b, 0x60, 0x50, 0x22, 0x0c, 0x0c, 0x85, 0x01}, 1)
	if !bytes.Equal(got, []byte{45, 45, 45, 45, 45, 65, 45, 45, 45, 66}) {
		t.Error(got)
	}
}

func TestCmap(t *testing.T) {
	c := readCmap([]byte("1 begincodespacerange <0000> <ffff> endcodespacerange 1 beginbfchar <0003> <00660069> endbfchar 2 beginbfrange <0010> <0012> <0041> <0020> <0021> [<0058> <20ac>] endbfrange"))
	for k, want := range map[int]string{3: "fi", 0x10: "A", 0x12: "C", 0x21: "€"} {
		if c.m[k] != want {
			t.Errorf("%x is %q", k, c.m[k])
		}
	}
}

func TestRefuses(t *testing.T) {
	d := &Doc{}
	d.Add(100, 100)
	locked := bytes.Replace(d.Bytes(), []byte("/Root"), []byte("/Encrypt 1 0 R/Root"), 1)
	if _, _, err := Read(locked, 1); err != ErrEncrypted {
		t.Error(err)
	}
	if _, _, err := Read([]byte("hello"), 1); err != ErrNotPDF {
		t.Error(err)
	}
	if _, _, err := Read([]byte("%PDF-1.4 nothing"), 1); err != ErrDamaged {
		t.Error(err)
	}
}

// Damaged and hostile files must end in an error or in partial text, never in a crash or an endless loop.
func TestDamaged(t *testing.T) {
	d := &Doc{}
	s := d.Add(300, 300)
	s.Text(10, 20, Sans, 10, Color{}, "Hello world")
	r := rand.New(rand.NewPCG(1, 2))
	for _, b := range [][]byte{d.Bytes(), load(t, "browser.pdf"), load(t, "cairo.pdf")} {
		for range 120 {
			x := bytes.Clone(b)
			for range 1 + r.IntN(30) {
				x[r.IntN(len(x))] = byte(r.IntN(256))
			}
			_, _, _ = Read(x[:len(x)-r.IntN(len(x)/2)], 3)
		}
	}
	loop := []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Kids[2 0 R 3 0 R]>>endobj 3 0 obj<</Type/Page/Contents 4 0 R/Resources<</XObject<</A 4 0 R>>>>>>endobj 4 0 obj<</Subtype/Form/Length 10>>stream\n/A Do /A Do\nendstream endobj trailer<</Root 1 0 R>>")
	if _, n, err := Read(loop, 5); err != nil || n != 1 {
		t.Error(n, err)
	}
	if _, _, err := Read([]byte("%PDF-1.4 1 0 obj "+strings.Repeat("[", 100000)), 1); err != ErrDamaged {
		t.Error(err)
	}
}
