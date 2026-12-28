package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidID = errors.New("store: invalid id")
	ErrNotFound  = errors.New("store: result not found")
)

// Store keeps one result file per job id inside a data directory.
type Store struct {
	dir string
}

// New returns a store rooted at dir, creating the directory if needed.
func New(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("store: create data dir: %w", err)
	}
	return &Store{dir: abs}, nil
}

// Dir returns the absolute data directory.
func (s *Store) Dir() string { return s.dir }

// Path returns the file that holds the result for id.
func (s *Store) Path(id string) (string, error) {
	if id == "" {
		return "", ErrInvalidID
	}
	abs, err := filepath.Abs(filepath.Join(s.dir, id))
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(abs, s.dir+string(filepath.Separator)) {
		return "", ErrInvalidID
	}
	return abs, nil
}

// Put writes the result for id, replacing any earlier one.
func (s *Store) Put(id string, data []byte) error {
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

// Get reads the result for id.
func (s *Store) Get(id string) ([]byte, error) {
	p, err := s.Path(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

// Remove deletes the result for id. Removing a missing result is not an error.
func (s *Store) Remove(id string) error {
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
