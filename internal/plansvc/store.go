package plansvc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/planfile"
)

// Store keeps plans by id. A host with one plan per session keys them by
// the session (dun: its session file); a gateway, by whatever names its
// plans. A missing plan loads as empty Data, not an error.
type Store interface {
	// Load is plan id as stored.
	Load(ctx context.Context, id string) (Data, error)
	// Update changes plan id with fn and keeps the result; on an error
	// from fn (or the write) nothing changes. Updates of one plan are one
	// at a time.
	Update(ctx context.Context, id string, fn func(*Data) error) error
}

// FileStore keeps each plan in a sidecar file in dun's format
// (<session>.plan.json): an existing session's plan loads as it is.
type FileStore struct {
	// Path is plan id's file. Nil: id is a dun session file, and the plan
	// is its sidecar (SessionFile).
	Path func(id string) string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

var _ Store = (*FileStore)(nil)

// DirStore is a FileStore keeping plan id in dir/<id>.plan.json.
func DirStore(dir string) *FileStore {
	return &FileStore{Path: func(id string) string { return filepath.Join(dir, id+".plan.json") }}
}

func (s *FileStore) path(id string) string {
	if s.Path != nil {
		return s.Path(id)
	}
	return SessionFile(id)
}

func (s *FileStore) lock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks == nil {
		s.locks = map[string]*sync.Mutex{}
	}
	l := s.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	return l
}

// Load reads plan id's file; a missing file is an empty plan.
func (s *FileStore) Load(_ context.Context, id string) (Data, error) {
	return s.read(id)
}

func (s *FileStore) read(id string) (Data, error) {
	p := s.path(id)
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return Data{}, nil
	}
	d, ok := ReadFile(p)
	if !ok {
		return Data{}, errors.New(p + " is not a plan sidecar")
	}
	return d, nil
}

// Update reads plan id, changes it with fn and writes it.
func (s *FileStore) Update(_ context.Context, id string, fn func(*Data) error) error {
	l := s.lock(id)
	l.Lock()
	defer l.Unlock()
	d, err := s.read(id)
	if err != nil {
		return err
	}
	prev := d.Graph.Clone()
	if err := fn(&d); err != nil {
		return err
	}
	planfile.StampBoxes(&prev, &d.Graph, time.Now(), planfile.DefaultBox) // a step's time box (planfile box.go)
	p := s.path(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return WriteFile(p, d)
}

// MapStore keeps plans in memory: a host with nothing to persist, and tests.
// An Update holds its plan only, so fn may Load another (a Refs resolving
// needs on other plans does).
type MapStore struct {
	mu    sync.Mutex
	m     map[string]Data
	locks map[string]*sync.Mutex
}

var _ Store = (*MapStore)(nil)

// Load is plan id.
func (s *MapStore) Load(_ context.Context, id string) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id].Clone(), nil
}

// Update changes plan id with fn.
func (s *MapStore) Update(_ context.Context, id string, fn func(*Data) error) error {
	s.mu.Lock()
	if s.locks == nil {
		s.locks = map[string]*sync.Mutex{}
	}
	l := s.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	s.mu.Unlock()
	l.Lock()
	defer l.Unlock()
	s.mu.Lock()
	d := s.m[id].Clone()
	s.mu.Unlock()
	prev := d.Graph.Clone()
	if err := fn(&d); err != nil {
		return err
	}
	planfile.StampBoxes(&prev, &d.Graph, time.Now(), planfile.DefaultBox) // a step's time box (planfile box.go)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]Data{}
	}
	s.m[id] = d
	return nil
}

// IDs is the plans kept, in no order: a host listing them for its Refs.
func (s *MapStore) IDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.m))
	for id := range s.m {
		out = append(out, id)
	}
	return out
}
