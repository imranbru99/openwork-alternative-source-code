// Package tree looks at the chosen folder and never beyond it.
//
// All access goes through os.Root, which refuses every path that leads out of
// the folder, also through links. Links inside of the folder are not followed either.
package tree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/imranbru99/openwork-alternative-source-code/internal/names"
	"github.com/imranbru99/openwork-alternative-source-code/internal/plain"
)

// Rule limits what may happen to files.
type Rule struct {
	Match string `json:"match"`
	Say   string `json:"say"` // never: not even looked at; read: never moved or replaced; private: nothing about it goes to a model
	Note  string `json:"note,omitempty"`
	Team  bool   `json:"team,omitempty"` // from the server of the team
}

// Says are the possible rules.
var Says = []string{"never", "read", "private"}

// Check reports why a rule cannot be used.
func (r Rule) Check() error {
	if !slices.Contains(Says, r.Say) {
		return errors.New("a rule says never, read or private")
	}
	return names.Pattern(r.Match)
}

// File is a file that can be worked with.
type File struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Time    int64  `json:"time"` // of the last change, in nanoseconds
	Fixed   bool   `json:"fixed,omitempty"`
	Private bool   `json:"private,omitempty"`
}

// Left is something that stays as it is, with the reason.
type Left struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	Rest bool   `json:"rest,omitempty"` // no rule of the job fitted
}

// List is what was found.
type List struct {
	Files []File
	Dirs  []string
	Left  []Left
	taken map[string]string // key of everything that exists, with its spelling
	open  map[string]bool   // folders that were looked into
}

// IsDir reports whether something may be put into this folder.
func (l *List) IsDir(p string) bool { return l.open[p] }

// Taken returns the spelling of what already has this name.
func (l *List) Taken(p string) (string, bool) { s, ok := l.taken[names.Key(p)]; return s, ok }

// Tree is an open folder.
type Tree struct {
	Dir   string
	Rules []Rule
	root  *os.Root
}

// Place turns what a person typed into the real path of a folder that may be used.
func Place(dir string, own ...string) (string, error) {
	dir = strings.TrimSpace(dir)
	home, _ := os.UserHomeDir()
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		dir = home + dir[1:]
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("write the whole path of the folder, from the beginning")
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(dir))
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return "", errors.New("you have no right to open this folder")
		}
		return "", errors.New("this folder does not exist")
	}
	st, err := os.Stat(real)
	if err != nil || !st.IsDir() {
		return "", errors.New("this is not a folder")
	}
	if real == filepath.VolumeName(real)+string(filepath.Separator) {
		return "", errors.New("this is the whole computer; choose a folder with your files")
	}
	if h, err := filepath.EvalSymlinks(home); err == nil && (within(h, real) || real == h) {
		return "", errors.New("this folder holds all your files and settings; choose a folder inside of it")
	}
	if runtime.GOOS != "windows" {
		for _, s := range []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib64", "/proc", "/run/systemd", "/sbin", "/sys", "/usr", "/System", "/Library", "/Applications", "/var/lib", "/var/log"} {
			if real == s || within(real, s) {
				return "", errors.New("this folder belongs to the system")
			}
		}
	} else if up := strings.ToUpper(real); strings.Contains(up, `\WINDOWS`) || strings.Contains(up, `\PROGRAM FILES`) {
		return "", errors.New("this folder belongs to the system")
	}
	for _, o := range own {
		if o, err := filepath.EvalSymlinks(o); err == nil && (real == o || within(o, real) || within(real, o)) {
			return "", errors.New("this program keeps its own records there; choose another folder")
		}
	}
	return real, nil
}

func within(p, dir string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != "." && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// Open opens a folder that Place has accepted.
func Open(dir string, rules []Rule) (*Tree, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the folder cannot be opened: %s", Reason(err))
	}
	return &Tree{dir, rules, r}, nil
}

// Close ends the access.
func (t *Tree) Close() error { return t.root.Close() }

// Root gives access for changes.
func (t *Tree) Root() *os.Root { return t.root }

// Says returns the strictest rules for a path.
func (t *Tree) Says(p string) (never, fixed, private bool) {
	for _, r := range t.Rules {
		if names.Match(r.Match, p) {
			switch r.Say {
			case "never":
				never = true
			case "read":
				fixed = true
			case "private":
				private = true
			}
		}
	}
	return
}

// Reason describes an error of the system in short words.
func Reason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, fs.ErrPermission):
		return "you have no right to do this here"
	case errors.Is(err, fs.ErrNotExist):
		return "it is not there any more"
	case errors.Is(err, fs.ErrExist):
		return "the name is taken"
	case full(err):
		return "the disk is full"
	case readOnly(err):
		return "the disk can only be read"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err.Error()
	}
	return err.Error()
}

var system = map[string]bool{"thumbs.db": true, "desktop.ini": true, "ehthumbs.db": true, "icon\r": true, "$recycle.bin": true, "system volume information": true, "lost+found": true, "node_modules": true, "__pycache__": true}

const (
	mostFiles = 1_000_000
	deepest   = 60
)

// Hidden reports files that belong to the system or to another program.
func hidden(n string) string {
	switch l := strings.ToLower(n); {
	case strings.HasPrefix(n, names.Mine):
		return "a leftover of this program"
	case strings.HasPrefix(n, "."):
		return "hidden"
	case strings.HasPrefix(n, "~$"):
		return "an office program has the file next to it open"
	case system[l]:
		return "belongs to the system or to a program"
	case strings.HasSuffix(l, ".tmp") || strings.HasSuffix(l, ".part") || strings.HasSuffix(l, ".crdownload"):
		return "not finished yet"
	case strings.HasSuffix(l, ".app") || strings.HasSuffix(l, ".photoslibrary"):
		return "a program or library that must stay together"
	}
	return ""
}

// Scan lists the folder. progress is called now and then with the number of files.
func (t *Tree) Scan(ctx context.Context, progress func(int)) (*List, error) {
	l := &List{taken: map[string]string{}, open: map[string]bool{}}
	leave := func(p, why string) { l.Left = append(l.Left, Left{Path: p, Why: why}) }
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := t.root.Open(dir)
		if err != nil {
			if dir == "." {
				return fmt.Errorf("the folder cannot be opened: %s", Reason(err))
			}
			leave(dir, Reason(err))
			return nil
		}
		ds, err := f.ReadDir(-1)
		_ = f.Close()
		if err != nil {
			leave(dir, Reason(err))
		}
		slices.SortFunc(ds, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		if dir != "." && slices.ContainsFunc(ds, func(d fs.DirEntry) bool {
			return d.Name() == ".git" || d.Name() == ".hg" || d.Name() == ".svn"
		}) {
			leave(dir, "the project of a programmer; its files must stay together")
			return nil
		}
		if err == nil && dir != "." {
			l.open[dir] = true
			l.Dirs = append(l.Dirs, dir)
		}
		for _, d := range ds {
			p := path.Join(dir, d.Name())
			if !utf8.ValidString(d.Name()) {
				leave(p, "its name has signs this program cannot write back")
				continue
			}
			l.taken[names.Key(p)] = p
			if strings.ContainsFunc(d.Name(), unicode.IsControl) {
				leave(p, "its name has signs that cannot be seen")
				continue
			}
			if why := hidden(d.Name()); why != "" {
				leave(p, why)
				continue
			}
			never, fixed, private := t.Says(p)
			if never {
				leave(p, "a rule says never")
				continue
			}
			st, err := t.root.Lstat(p)
			if err != nil {
				leave(p, Reason(err))
				continue
			}
			switch m := st.Mode(); {
			case m&fs.ModeSymlink != 0:
				leave(p, "a link; links are not followed")
			case m.IsDir():
				if depth >= deepest {
					leave(p, "too many folders in each other")
					continue
				}
				if err := walk(p, depth+1); err != nil {
					return err
				}
			case !m.IsRegular():
				leave(p, "not an ordinary file")
			default:
				l.Files = append(l.Files, File{p, st.Size(), st.ModTime().UnixNano(), fixed, private})
				if n := len(l.Files); n > mostFiles {
					return errors.New("there are more than a million files in this folder; choose a smaller one")
				} else if n%500 == 0 && progress != nil {
					progress(n)
				}
			}
		}
		return nil
	}
	return l, walk(".", 0)
}

// Stat returns what is at a path, without following any link on the way.
func (t *Tree) Stat(p string) (fs.FileInfo, error) {
	for i, c := range p {
		if c == '/' {
			st, err := t.root.Lstat(p[:i])
			if err != nil {
				return nil, err
			}
			if !st.IsDir() {
				return nil, &fs.PathError{Op: "open", Path: p[:i], Err: errors.New("this is not a folder any more")}
			}
		}
	}
	return t.root.Lstat(p)
}

// OpenFile opens an ordinary file for reading.
func (t *Tree) OpenFile(p string) (*os.File, fs.FileInfo, error) {
	if never, _, _ := t.Says(p); never {
		return nil, nil, errors.New("a rule says never")
	}
	st, err := t.Stat(p)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, errors.New("this is not an ordinary file")
	}
	f, err := t.root.Open(p)
	if err != nil {
		return nil, nil, err
	}
	if now, err := f.Stat(); err != nil || !os.SameFile(st, now) {
		_ = f.Close()
		return nil, nil, errors.New("the file was exchanged at this moment")
	}
	return f, st, nil
}

// Bytes reads a file of at most n bytes.
func (t *Tree) Bytes(p string, n int64) ([]byte, error) {
	f, st, err := t.OpenFile(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if st.Size() > n {
		return nil, fmt.Errorf("the file is larger than %d MB", n>>20)
	}
	b, err := io.ReadAll(io.LimitReader(f, n+1))
	if err == nil && int64(len(b)) > n {
		err = errors.New("the file grew while it was read")
	}
	return b, err
}

// Sum is the fingerprint of the contents.
func (t *Tree) Sum(ctx context.Context, p string) (string, error) {
	f, _, err := t.OpenFile(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, &stopper{ctx, f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type stopper struct {
	ctx context.Context
	r   io.Reader
}

func (s *stopper) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}

// Show makes a path safe to look at.
func Show(p string) string { return plain.Line(p) }
