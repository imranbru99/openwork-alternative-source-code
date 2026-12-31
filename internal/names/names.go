// Package names decides which names a file may get, which names are the same
// for a computer that ignores case, and which patterns a path fits.
//
// Paths are relative to the chosen folder and use / on every system.
package names

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
)

// Longest is the number of bytes one name may have. Systems allow 255; the rest is for “ (2)” and short-lived names.
const Longest = 235

const longestPath = 1000

// Key brings together what some computers treat as one name: capital and small
// letters, and letters with an accent written as one sign or as two.
func Key(p string) string {
	ascii := true
	for i := 0; i < len(p); i++ {
		if p[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(p)
	}
	return norm.NFC.String(strings.Map(plain.Fold, norm.NFC.String(p)))
}

var devices = func() map[string]bool {
	m := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}
	for _, d := range []string{"COM", "LPT"} {
		for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"} {
			m[d+n] = true
		}
	}
	return m
}()

func device(s string) bool {
	s, _, _ = strings.Cut(s, ".")
	return devices[strings.ToUpper(strings.TrimRight(s, " "))]
}

const forbidden = `<>:"/\|?*`

// Check reports why a path cannot be the new place of a file. The rules are
// those of the strictest system, so that a folder can be copied anywhere.
func Check(p string) error {
	if p == "" {
		return errors.New("the name is empty")
	}
	if !utf8.ValidString(p) {
		return errors.New("the name has broken signs in it")
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") {
		return errors.New("the place must be inside of the folder, so it cannot begin with " + p[:1])
	}
	if len(p) > longestPath {
		return errors.New("the whole path is too long")
	}
	for _, s := range strings.Split(p, "/") {
		switch {
		case s == "":
			return errors.New("a folder without a name")
		case s == "." || s == "..":
			return errors.New("“" + s + "” would lead out of the folder")
		case len(s) > Longest:
			return fmt.Errorf("“%s” is too long for some computers", plain.Cut(s, 40))
		case strings.ContainsAny(s, forbidden):
			return fmt.Errorf("“%s” has a sign that Windows does not allow (%s)", plain.Cut(s, 60), `< > : " \ | ? *`)
		case strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.HasPrefix(s, " "):
			return fmt.Errorf("“%s” begins or ends with a blank or a dot", plain.Cut(s, 60))
		case device(s):
			return fmt.Errorf("“%s” is the name of a device on Windows", s)
		case strings.HasPrefix(s, Mine):
			return errors.New("names that begin with " + Mine + " belong to this program")
		}
		for _, r := range s {
			if unicode.IsControl(r) || plain.Hidden(r) || r == utf8.RuneError {
				return fmt.Errorf("“%s” has signs that cannot be seen", plain.Line(plain.Cut(s, 60)))
			}
		}
	}
	return nil
}

// Mine begins the short-lived names this program uses while it works.
const Mine = ".onionskin-"

// Clean turns a text into something that can be part of a name.
func Clean(s string) string {
	s = norm.NFC.String(strings.ToValidUTF8(s, ""))
	var b strings.Builder
	for _, r := range s {
		switch {
		case plain.Hidden(r):
		case unicode.IsControl(r) || unicode.IsSpace(r):
			b.WriteByte(' ')
		case strings.ContainsRune(`/\|:`, r):
			b.WriteByte('-')
		case strings.ContainsRune(forbidden, r):
		default:
			b.WriteRune(r)
		}
	}
	return strings.Trim(strings.Join(strings.Fields(b.String()), " "), " .")
}

// Split separates the ending of a name. “archive.tar.gz” has the ending “.tar.gz”.
func Split(name string) (stem, ext string) {
	ext = path.Ext(name)
	stem = strings.TrimSuffix(name, ext)
	if stem == "" || strings.ContainsAny(ext, " ") || len(ext) > 12 {
		return name, ""
	}
	if s, ok := strings.CutSuffix(strings.ToLower(stem), ".tar"); ok && s != "" {
		return stem[:len(stem)-4], stem[len(stem)-4:] + ext
	}
	return stem, ext
}

// Fit shortens a name to the allowed length without touching its ending and
// without cutting a letter from its accent.
func Fit(name string, most int) string {
	if len(name) <= most {
		return name
	}
	stem, ext := Split(name)
	room := most - len(ext)
	if room < 1 {
		stem, ext, room = name, "", most
	}
	cut := 0
	for i, r := range stem {
		if i > room {
			break
		}
		if !unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) && r != 0x200d && r != 0x200c && !(r >= 0xfe00 && r <= 0xfe0f) {
			cut = i
		}
	}
	return strings.TrimRight(stem[:cut], " .") + ext
}

// Numbered returns “name (2).ext”.
func Numbered(p string, n int) string {
	dir, base := path.Split(p)
	stem, ext := Split(base)
	tail := fmt.Sprintf(" (%d)", n)
	return dir + Fit(stem, Longest-len(ext)-len(tail)) + tail + ext
}

// Pattern checks a pattern a person has typed.
func Pattern(p string) error {
	switch {
	case strings.TrimSpace(p) == "":
		return errors.New("the pattern is empty")
	case len(p) > 300 || strings.Count(p, "*") > 20:
		return errors.New("the pattern is too long")
	case strings.HasPrefix(p, "/") || strings.Contains(p, `\`):
		return errors.New("write the pattern from the chosen folder on, with / between folders")
	case plain.Line(p) != p:
		return errors.New("the pattern has signs that cannot be seen")
	}
	for _, s := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		if s == "" || s == "." || s == ".." {
			return errors.New("the pattern cannot lead out of the folder")
		}
	}
	return nil
}

// Match reports whether a path fits a pattern. * stands for any signs in a name,
// ? for one sign, ** for any number of folders. A pattern without / fits a name
// at any depth, and a pattern that fits a folder fits everything in it.
func Match(pattern, p string) bool {
	pattern, p = Key(strings.TrimSuffix(strings.TrimSpace(pattern), "/")), Key(p)
	if pattern == "" {
		return false
	}
	ps, segs := strings.Split(pattern, "/"), strings.Split(p, "/")
	if len(ps) == 1 && ps[0] != "**" {
		for _, s := range segs {
			if one(ps[0], s) {
				return true
			}
		}
		return false
	}
	// at[j]: the first patterns fit the first j names
	at := make([]bool, len(segs)+1)
	at[0] = true
	for _, q := range ps {
		next := make([]bool, len(segs)+1)
		if q == "**" {
			on := false
			for j := range next {
				on = on || at[j]
				next[j] = on
			}
		} else {
			for j, s := range segs {
				next[j+1] = at[j] && one(q, s)
			}
		}
		at = next
	}
	for j := 1; j < len(at); j++ {
		if at[j] {
			return true
		}
	}
	return false
}

func one(pattern, s string) bool {
	p, t := []rune(pattern), []rune(s)
	i, j, star, mark := 0, 0, -1, 0
	for j < len(t) {
		switch {
		case i < len(p) && p[i] == '*':
			star, mark = i, j
			i++
		case i < len(p) && (p[i] == '?' || p[i] == t[j]):
			i++
			j++
		case star >= 0:
			mark++
			i, j = star+1, mark
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}
