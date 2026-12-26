package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

const (
	DefaultFile = "montago.json"
	maxHistory  = 200
	staleLock   = time.Minute
)

// Store reads and writes one project file and its revision history.
type Store struct{ Path string }

type Revision struct {
	Number int       `json:"revision"`
	Label  string    `json:"label"`
	Time   time.Time `json:"time"`
	Hash   string    `json:"hash"`
}

type history struct {
	Current int        `json:"current"` // Number of the live revision
	Entries []Revision `json:"entries"`
}

func (s Store) StateDir() string {
	return filepath.Join(filepath.Dir(s.Path), ".montago", strings.TrimSuffix(filepath.Base(s.Path), ".json"))
}
func (s Store) snapshot(n int) string {
	return filepath.Join(s.StateDir(), "history", fmt.Sprintf("%06d.json", n))
}
func (s Store) indexPath() string { return filepath.Join(s.StateDir(), "history", "index.json") }

func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// WriteAtomic replaces a file without ever exposing partial content.
func WriteAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s Store) read() ([]byte, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errs.New(errs.NotFound, "no project at %s", s.Path).
			WithHint("create one with project init, or select one with --project")
	}
	return b, err
}

func (s Store) Load() (*Project, error) {
	b, err := s.read()
	if err != nil {
		return nil, err
	}
	return Decode(b)
}

// lock serializes writers across processes.
func (s Store) lock() (func(), error) {
	return Lock(filepath.Join(s.StateDir(), "lock"), "project")
}

// Lock takes the lock file at path, waiting a while for another process to release
// it. The name of what it protects is used in the error.
func Lock(path, what string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		// Windows reports a lock being deleted as a permission error.
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
			return nil, err
		}
		if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > staleLock {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errs.New(errs.Conflict, "the %s is locked by another process", what).
				WithHint("if no other montago process is running, delete %s", path)
		}
	}
}

func (s Store) loadHistory() (*history, error) {
	h := &history{}
	b, err := os.ReadFile(s.indexPath())
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, h); err != nil {
		return nil, errs.New(errs.Internal, "history index is damaged: %s", err).WithHint("delete %s to start a new history", s.StateDir())
	}
	return h, nil
}

func (h *history) at() int {
	for i, e := range h.Entries {
		if e.Number == h.Current {
			return i
		}
	}
	return -1
}

// push records data as the newest revision, discarding any redo entries.
func (s Store) push(h *history, label string, data []byte) error {
	keep := h.Entries[:h.at()+1]
	n := 1
	if len(keep) > 0 {
		n = keep[len(keep)-1].Number + 1
	}
	for _, e := range h.Entries[len(keep):] {
		os.Remove(s.snapshot(e.Number))
	}
	if err := WriteAtomic(s.snapshot(n), data); err != nil {
		return err
	}
	h.Entries = append(keep, Revision{Number: n, Label: label, Time: time.Now().UTC(), Hash: hash(data)})
	h.Current = n
	for len(h.Entries) > maxHistory {
		os.Remove(s.snapshot(h.Entries[0].Number))
		h.Entries = h.Entries[1:]
	}
	return nil
}

func (s Store) saveHistory(h *history) error {
	b, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(s.indexPath(), b)
}

// absorb records the file on disk if it differs from the current revision, so
// hand edits (and a crash between our two writes) are never lost.
func (s Store) absorb(h *history, data []byte) error {
	if i := h.at(); i >= 0 && h.Entries[i].Hash == hash(data) {
		return nil
	}
	label := "external edit"
	if len(h.Entries) == 0 {
		label = "initial"
	}
	return s.push(h, label, data)
}

// Create writes a new project; it refuses to replace an existing file.
func (s Store) Create(p *Project) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Stat(s.Path); err == nil {
		return errs.New(errs.Conflict, "%s already exists", s.Path)
	}
	data, err := p.Encode()
	if err != nil {
		return err
	}
	h, err := s.loadHistory()
	if err != nil {
		return err
	}
	if err := s.push(h, "project_create", data); err != nil {
		return err
	}
	if err := WriteAtomic(s.Path, data); err != nil {
		return err
	}
	return s.saveHistory(h)
}

// Update runs edit on the project under the lock and saves the result as one
// revision. Nothing is written if edit fails, the result is invalid, or save
// is false. It returns the live revision number.
func (s Store) Update(label string, save bool, edit func(*Project) error) (int, error) {
	if save {
		if _, err := s.read(); err != nil { // before creating a state directory
			return 0, err
		}
		unlock, err := s.lock()
		if err != nil {
			return 0, err
		}
		defer unlock()
	}
	old, err := s.read()
	if err != nil {
		return 0, err
	}
	p, err := Decode(old)
	if err != nil {
		return 0, err
	}
	if err := edit(p); err != nil {
		return 0, err
	}
	if err := p.Validate(); err != nil {
		return 0, err
	}
	data, err := p.Encode()
	if err != nil {
		return 0, err
	}
	if err := checkSchema(data); err != nil {
		return 0, err
	}
	h, err := s.loadHistory()
	if err != nil {
		return 0, err
	}
	if !save || hash(old) == hash(data) {
		return h.Current, nil
	}
	if err := s.absorb(h, old); err != nil {
		return 0, err
	}
	if err := s.push(h, label, data); err != nil {
		return 0, err
	}
	if err := WriteAtomic(s.Path, data); err != nil {
		return 0, err
	}
	return h.Current, s.saveHistory(h)
}

// Step moves through history: -1 undoes, +1 redoes. It returns the revision that
// was undone or redone.
func (s Store) Step(dir int) (*Revision, error) {
	data, err := s.read()
	if err != nil {
		return nil, err
	}
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	h, err := s.loadHistory()
	if err != nil {
		return nil, err
	}
	if err := s.absorb(h, data); err != nil {
		return nil, err
	}
	i := h.at()
	j := i + dir
	if j < 0 || j >= len(h.Entries) {
		return nil, errs.New(errs.Conflict, "nothing to %s", map[int]string{-1: "undo", 1: "redo"}[dir])
	}
	snap, err := os.ReadFile(s.snapshot(h.Entries[j].Number))
	if err != nil {
		return nil, err
	}
	if hash(snap) != h.Entries[j].Hash {
		return nil, errs.New(errs.Internal, "history snapshot %d is damaged", h.Entries[j].Number)
	}
	h.Current = h.Entries[j].Number
	if err := WriteAtomic(s.Path, snap); err != nil {
		return nil, err
	}
	return &h.Entries[max(i, j)], s.saveHistory(h)
}

// History lists revisions and the live revision number.
func (s Store) History() ([]Revision, int, error) {
	if _, err := s.read(); err != nil {
		return nil, 0, err
	}
	h, err := s.loadHistory()
	if err != nil {
		return nil, 0, err
	}
	return h.Entries, h.Current, nil
}
