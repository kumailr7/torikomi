// Package store persists the session and checklist in a workspace directory
// (default ./.tf-importium). The file lock keeps the UI and CLI from
// overwriting each other's step status.
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"tf-importium/internal/model"
)

type Store struct {
	Dir string
	mu  sync.Mutex
}

func Open(dir string) (*Store, error) {
	if dir == "" {
		dir = ".tf-importium"
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"", "discovery", "backups", "plans"} {
		if err := os.MkdirAll(filepath.Join(abs, sub), 0o700); err != nil {
			return nil, err
		}
	}
	// the workspace holds raw state with secrets: keep it out of git by default
	_ = os.WriteFile(filepath.Join(abs, ".gitignore"), []byte("*\n"), 0o600)
	return &Store{Dir: abs}, nil
}

func (s *Store) Path(parts ...string) string {
	return filepath.Join(append([]string{s.Dir}, parts...)...)
}

func (s *Store) Load() (*model.Checklist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() (*model.Checklist, error) {
	b, err := os.ReadFile(s.Path("checklist.json"))
	if err != nil {
		return nil, err
	}
	var cl model.Checklist
	return &cl, json.Unmarshal(b, &cl)
}

func (s *Store) Save(cl *model.Checklist) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(cl)
}

func (s *Store) save(cl *model.Checklist) error {
	b, err := json.MarshalIndent(cl, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.Path("checklist.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path("checklist.json"))
}

// Update loads, mutates and saves under one lock.
func (s *Store) Update(fn func(*model.Checklist) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cl, err := s.load()
	if err != nil {
		return err
	}
	if err := fn(cl); err != nil {
		return err
	}
	return s.save(cl)
}
