package names

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheck(t *testing.T) {
	for _, s := range []string{"a", "Invoices/2026/Büro.pdf", "حساب.pdf", "a.b.c", "-x", "console.txt", "x/.hidden", "日本/語", "COM10", "a (2).txt"} {
		if err := Check(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", "/a", "~/a", "a//b", "a/", ".", "..", "a/../b", "../a", "a/./b", "a.", "a ", " a", "CON", "con.txt", "x/nul", "Lpt1.log", "COM¹", "a:b", `a\b`, "a?b", "a*", "a|b", "a<b", `a"b`, "a\x00b", "a\nb", "a\u202eb", "a\u200bb", "\xff\xfe", strings.Repeat("x", 236), strings.Repeat("ab/", 400) + "x", ".onionskin-1", "a/.onionskin-1"} {
		if Check(s) == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

func TestKey(t *testing.T) {
	for _, p := range [][2]string{{"README", "readme"}, {"Büro", "BU\u0308RO"}, {"ſtraße", "Straße"}, {"ΣΑΣ", "σας"}, {"K", "\u212a"}} {
		if Key(p[0]) != Key(p[1]) {
			t.Errorf("%q and %q differ: %q %q", p[0], p[1], Key(p[0]), Key(p[1]))
		}
	}
	if Key("a") == Key("b") || Key("e") == Key("é") {
		t.Error("different names are the same")
	}
}

func TestFit(t *testing.T) {
	for _, s := range []string{strings.Repeat("ä", 300) + ".pdf", strings.Repeat("e\u0301", 200) + ".docx", strings.Repeat("👨‍👩‍👧", 40) + ".txt", strings.Repeat("İ", 200) + ".tar.gz", strings.Repeat("x", 300)} {
		got := Fit(s, Longest)
		_, e := Split(s)
		if len(got) > Longest || !utf8.ValidString(got) || !strings.HasSuffix(got, e) || Check(got) != nil {
			t.Errorf("%q", got)
		}
		n := Numbered("d/"+got, 12)
		if len(n) > Longest+2 || !strings.HasSuffix(n, " (12)"+e) || Check(n) != nil {
			t.Errorf("%q", n)
		}
	}
	if Fit(strings.Repeat("e\u0301", 200), 4) != "e\u0301" {
		t.Errorf("an accent was cut off: %q", Fit(strings.Repeat("e\u0301", 200), 4))
	}
	for in, want := range map[string]string{"a.pdf": "a (2).pdf", "x/a.tar.gz": "x/a (2).tar.gz", "Makefile": "Makefile (2)", ".env": ".env (2)", "Dr. Smith": "Dr. Smith (2)"} {
		if got := Numbered(in, 2); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{" a/b:c ": "a-b-c", "What? <now>": "What now", "x\u202e\u200b\ty": "x y", "..": "", "Smith & Co.": "Smith & Co", "\xffa": "a", "../../etc": "-..-etc"} {
		if got := Clean(in); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		p, s string
		want bool
	}{
		{"*.pdf", "a.PDF", true}, {"*.pdf", "x/y/a.pdf", true}, {"*.pdf", "a.pdfx", false},
		{"Private", "private/a", true}, {"Private/", "x/Private/a", true}, {"/x", "x", false},
		{"a/*.txt", "a/b.txt", true}, {"a/*.txt", "a/b/c.txt", false}, {"a/**", "a/b/c.txt", true}, {"a/**/c.txt", "a/c.txt", true},
		{"**/c", "x/y/c/d", true}, {"a/b", "a/b/c", true}, {"a/b", "x/a/b", false}, {"rep?rt*", "Report 1", true}, {"", "a", false},
		{"BÜRO*", "bu\u0308ro 1", true}, {"[a]", "a", false},
	} {
		if Match(c.p, c.s) != c.want {
			t.Errorf("%q %q", c.p, c.s)
		}
	}
	Match(strings.Repeat("*a", 20), strings.Repeat("a", 250)) // must end
	for _, p := range []string{"", "../x", "/a", `a\b`, "a//b", strings.Repeat("*", 21), "a\u202eb"} {
		if Pattern(p) == nil {
			t.Errorf("%q was accepted", p)
		}
	}
}
