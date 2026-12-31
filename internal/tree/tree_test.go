package tree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func put(t *testing.T, d string, ps ...string) {
	t.Helper()
	for _, p := range ps {
		f := filepath.Join(d, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPlace(t *testing.T) {
	d := t.TempDir()
	home, own := filepath.Join(d, "home"), filepath.Join(d, "home/.config/onionskin")
	put(t, d, "home/docs/a", "home/.config/onionskin/x", "file")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if p, err := Place(filepath.Join(home, "docs"), own); err != nil || filepath.Base(p) != "docs" {
		t.Fatal(p, err)
	}
	if p, err := Place("~/docs", own); err != nil || filepath.Base(p) != "docs" {
		t.Fatal(p, err)
	}
	bad := []string{"", "docs", "./docs", home, d, string(filepath.Separator), filepath.Join(d, "file"), filepath.Join(d, "nothing"), own, filepath.Join(home, ".config"), filepath.Join(home, "docs/..")}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("/etc", filepath.Join(home, "docs/link")); err != nil {
			t.Fatal(err)
		}
		bad = append(bad, "/etc", "/usr/share", "/proc/self", filepath.Join(home, "docs/link"))
	}
	for _, b := range bad {
		if p, err := Place(b, own); err == nil {
			t.Errorf("%q was accepted as %s", b, p)
		}
	}
}

func TestScan(t *testing.T) {
	d, out := t.TempDir(), t.TempDir()
	put(t, out, "secret")
	put(t, d, "a.txt", "sub/b.txt", ".hidden", "sub/.git-is-not/x", "code/.git/HEAD", "code/main.go", "~$a.docx", "Thumbs.db", "x.part", "never/c", "read/d", "private/e", ".onionskin-1")
	if runtime.GOOS != "windows" {
		for a, b := range map[string]string{"out": out, "in": "sub", "file": "a.txt", "loop": ".", "broken": "nowhere"} {
			if err := os.Symlink(b, filepath.Join(d, a)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if runtime.GOOS == "linux" {
		put(t, d, "bad\xffname", "li\nne")
	}
	r, err := Open(d, []Rule{{Match: "never", Say: "never"}, {Match: "READ/*", Say: "read"}, {Match: "private", Say: "private"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	l, err := r.Scan(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, f := range l.Files {
		s := f.Path
		if f.Fixed {
			s += "!"
		}
		if f.Private {
			s += "?"
		}
		got = append(got, s)
	}
	if strings.Join(got, " ") != "a.txt private/e? read/d! sub/b.txt" {
		t.Error(got)
	}
	left := map[string]string{}
	for _, x := range l.Left {
		left[x.Path] = x.Why
	}
	for p, why := range map[string]string{".hidden": "hidden", "code": "programmer", "~$a.docx": "open", "Thumbs.db": "system", "x.part": "finished", "never": "rule", ".onionskin-1": "leftover"} {
		if !strings.Contains(left[p], why) {
			t.Errorf("%s: %q", p, left[p])
		}
	}
	if runtime.GOOS == "linux" {
		for _, p := range []string{"out", "in", "file", "loop", "broken"} {
			if !strings.Contains(left[p], "link") {
				t.Errorf("%s: %q", p, left[p])
			}
		}
		if left["bad\xffname"] == "" || left["li\nne"] == "" {
			t.Error("a name that cannot be written back was not left alone")
		}
		for _, p := range []string{"out/secret", "in/b.txt", "loop/a.txt", "file"} {
			if _, _, err := r.OpenFile(p); err == nil {
				t.Errorf("%s was opened through a link", p)
			}
		}
	}
	if l.IsDir("code") || !l.IsDir("sub") || l.IsDir("a.txt") {
		t.Error("wrong folders")
	}
	if s, ok := l.Taken("THUMBS.DB"); !ok || s != "Thumbs.db" {
		t.Error(s, ok)
	}
	for _, p := range []string{"../" + filepath.Base(out) + "/secret", "never/c", "/etc/passwd", "sub", "nothing"} {
		if _, _, err := r.OpenFile(p); err == nil {
			t.Errorf("%s was opened", p)
		}
	}
	if _, err := r.Bytes("a.txt", 2); err == nil {
		t.Error("a file over the limit was read")
	}
}
