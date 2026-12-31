// Package home keeps what belongs to one person: folders, own recipes, models
// and the connection to a team. Everything in it is readable by that person only.
package home

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/tree"
)

// Model is a connection to a language model set up on this computer.
type Model struct {
	Name   string  `json:"name"`          // what it is called here
	URL    string  `json:"url"`           // up to and including /v1
	Model  string  `json:"model"`         // what the service calls it
	Key    string  `json:"key,omitempty"` // empty for models on the own computer
	Window int     `json:"window,omitempty"`
	In     float64 `json:"in,omitempty"` // dollars for a million tokens
	Out    float64 `json:"out,omitempty"`
}

// Folder is a folder a person has chosen.
type Folder struct {
	ID      string      `json:"id"`
	Dir     string      `json:"dir"`
	Decimal string      `json:"decimal,omitempty"` // how numbers are written in it
	Order   string      `json:"order,omitempty"`   // what comes first in a date
	Rules   []tree.Rule `json:"rules,omitempty"`
}

// Recipe is a saved job.
type Recipe struct {
	ID  string  `json:"id"`
	Job job.Job `json:"job"`
}

// Time repeats a job while the program is open.
type Time struct {
	ID      string            `json:"id"`
	Folder  string            `json:"folder"`
	Job     job.Job           `json:"job"`
	Answers map[string]string `json:"answers,omitempty"`
	Hours   int               `json:"hours"` // between two times
	Alone   bool              `json:"alone"` // do what is sure without asking
	Off     bool              `json:"off,omitempty"`
	Next    time.Time         `json:"next"`
	Say     string            `json:"say,omitempty"` // what happened last
	Plan    string            `json:"plan,omitempty"`
}

// Config is config.json.
type Config struct {
	Folders []Folder `json:"folders,omitempty"`
	Recipes []Recipe `json:"recipes,omitempty"`
	Times   []Time   `json:"times,omitempty"`
	Models  []Model  `json:"models,omitempty"`
}

// Server is the connection to a team.
type Server struct {
	URL    string `json:"url"`
	Key    string `json:"key"`
	Device string `json:"device"`
	Team   string `json:"team"`
	Person string `json:"person"`
}

// Home is the folder of the program.
type Home struct{ Dir string }

// Open finds the folder: ONIONSKIN_HOME, or a folder in the usual place of the system.
func Open() (*Home, error) {
	d := os.Getenv("ONIONSKIN_HOME")
	if d == "" {
		c, err := os.UserConfigDir()
		if err != nil {
			return nil, errors.New("no home folder: set ONIONSKIN_HOME to a folder of your own")
		}
		d = filepath.Join(c, "onionskin")
	}
	d, err := filepath.Abs(d)
	if err != nil {
		return nil, err
	}
	return &Home{d}, os.MkdirAll(d, 0o700)
}

// Path joins names below the folder.
func (h *Home) Path(parts ...string) string {
	return filepath.Join(append([]string{h.Dir}, parts...)...)
}

// Load reads a JSON file. A missing file is no error.
func (h *Home) Load(name string, v any) error {
	b, err := os.ReadFile(h.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		if err = json.Unmarshal(b, v); err != nil {
			return fmt.Errorf("%s cannot be read: %w", h.Path(name), err)
		}
	}
	return err
}

// Save replaces a JSON file in one move.
func (h *Home) Save(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	p := h.Path(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	t, err := os.CreateTemp(filepath.Dir(p), ".new-*") // readable by the owner only
	if err != nil {
		return err
	}
	_, err = t.Write(append(b, '\n'))
	if err == nil {
		err = t.Sync()
	}
	if e := t.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(t.Name(), p)
	}
	if err != nil {
		_ = os.Remove(t.Name())
	}
	return err
}

// Server returns the connection to a team, or nil.
func (h *Home) Server() (*Server, error) {
	var s Server
	if err := h.Load("server.json", &s); err != nil || s.Key == "" {
		return nil, err
	}
	return &s, nil
}

// Forget removes the connection to a team.
func (h *Home) Forget() error {
	err := os.Remove(h.Path("server.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Only makes sure that one program at a time uses this home. The system releases it when the program ends in any way.
func (h *Home) Only() (release func(), ok bool, err error) {
	f, err := os.OpenFile(h.Path("lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if tryLock(f) != nil {
		_ = f.Close()
		return nil, false, nil
	}
	return func() { _ = f.Close() }, true, nil
}
